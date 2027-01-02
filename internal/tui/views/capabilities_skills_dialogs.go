package views

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const (
	skillDialogShow    = "show"
	skillDialogHub     = "hub"
	skillDialogReview  = "review"
	skillDialogInstall = "install"
	skillDialogUpdate  = "update"
	skillDialogAudit   = "audit"
	skillDialogPublish = "publish"
	skillDialogBundle  = "bundle"
	skillDialogOptOut  = "opt-out"
	skillDialogExport  = "export"
	skillDialogImport  = "import"
)

// skillDialog is the dialog open over the Skills section and what it is about.
type skillDialog struct {
	Kind       string
	Name       string
	Path       string
	Identifier string
	Source     string
	Hub        *skillsv1.HubSkill
	Write      *skillsv1.Waiting
	Bundle     *skillsv1.Bundle
}

type skillDialogProps struct {
	skillsPanelProps
	Dlg skillDialog
}

func (p skillDialogProps) close() { p.OnOpen(skillDialog{}) }

func renderSkillDialog(p skillsPanelProps, dlg skillDialog) element.Node {
	dp := skillDialogProps{skillsPanelProps: p, Dlg: dlg}
	switch dlg.Kind {
	case skillDialogShow:
		return skillShowDialog(dp)
	case skillDialogHub:
		return skillHubDialog(dp)
	case skillDialogReview:
		return skillReviewDialog(dp)
	case skillDialogInstall:
		return skillInstallDialog(dp)
	case skillDialogUpdate, skillDialogAudit:
		return skillTaskDialog(dp)
	case skillDialogPublish:
		return skillPublishDialog(dp)
	case skillDialogBundle:
		return skillBundleDialog(dp)
	case skillDialogOptOut:
		return skillOptOutDialog(dp)
	case skillDialogExport, skillDialogImport:
		return skillTransferDialog(dp)
	default:
		return nil
	}
}

// skillRun is the progress of one streaming skill operation.
type skillRun struct {
	Rev   uint64
	Busy  bool
	Done  bool
	Lines []*skillsv1.Line
	Err   string
}

// useSkillRun runs streaming skill operations for a dialog and cancels the active one when the dialog closes.
func useSkillRun(c *state.Ctx, runtime *rt.Runtime) (skillRun, func(func(context.Context, *rt.Services, func(*skillsv1.Line)) error), func()) {
	storeRef := state.UseRef(c, state.NewStore(skillRun{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	snap := state.Use(c, storeRef.Current)

	stop := func() {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		if cancelRef.Current == nil {
			return
		}
		cancelRef.Current()
		cancelRef.Current = nil
		cur := storeRef.Current.Get()
		cur.Busy = false
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	start := func(work func(context.Context, *rt.Services, func(*skillsv1.Line)) error) {
		stop()
		svcs := runtime.Services()
		if svcs == nil || svcs.Skills == nil {
			storeRef.Current.Set(skillRun{Rev: snap.Rev + 1, Done: true, Err: "Disconnected from server"})
			return
		}
		bg, cancel := context.WithCancel(runtime.Ctx())
		update := func(fn func(*skillRun)) {
			muRef.Current.Lock()
			defer muRef.Current.Unlock()
			if bg.Err() != nil {
				return
			}
			cur := storeRef.Current.Get()
			fn(&cur)
			cur.Rev++
			storeRef.Current.Set(cur)
		}
		muRef.Current.Lock()
		cancelRef.Current = cancel
		muRef.Current.Unlock()
		update(func(r *skillRun) { *r = skillRun{Rev: r.Rev, Busy: true} })
		go func() {
			defer cancel()
			err := work(bg, svcs, func(l *skillsv1.Line) {
				update(func(r *skillRun) { r.Lines = append(r.Lines[:len(r.Lines):len(r.Lines)], l) })
			})
			update(func(r *skillRun) {
				r.Busy = false
				r.Done = true
				r.Err = rt.DescribeError(err).Message
			})
		}()
	}
	state.UseEffect(c, func() state.Cleanup { return stop }, state.OnMount)
	return snap, start, stop
}

func renderSkillLog(t style.Theme, run skillRun, busy string) []element.Node {
	var lines []element.Node
	for _, l := range run.Lines {
		st := style.Style{FG: t.FG, TextWrap: style.WrapWord}
		switch l.GetTone() {
		case skillsv1.Tone_TONE_DETAIL:
			st.FG = t.FGSecondary
		case skillsv1.Tone_TONE_GOOD:
			st.FG = t.Success
		case skillsv1.Tone_TONE_WARN:
			st.FG = t.Warning
		case skillsv1.Tone_TONE_BAD:
			st.FG = t.Danger
		case skillsv1.Tone_TONE_HEADING:
			st.FG = t.FGHighlight
			st.Attrs = style.Bold
		case skillsv1.Tone_TONE_NOTE:
			st.FG = t.Primary
		}
		txt := strings.TrimRight(l.GetText(), "\n ")
		if txt == "" {
			if len(lines) == 0 {
				continue
			}
			txt = " "
		}
		lines = append(lines, component.Text(txt, st))
	}
	var out []element.Node
	if len(lines) > 0 {
		out = append(out, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...))
	}
	if run.Busy {
		out = append(out, kit.LoadingRow(t, busy))
	}
	if run.Err != "" {
		out = append(out, renderSkillBanner(t, style.Danger, run.Err))
	}
	return out
}

func renderSkillBanner(t style.Theme, tone style.Tone, msg string) element.Node {
	fg := t.Warning
	switch tone {
	case style.Danger:
		fg = t.Danger
	case style.Success:
		fg = t.Success
	}
	return kit.TintPanel(t, tone, 2, 0, component.Text(msg, style.Style{FG: fg, TextWrap: style.WrapWord}))
}

func skillFact(t style.Theme, label, value string) element.Node {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(11), TextWrap: style.WrapNone, FlexShrink: style.Off}),
		component.Text(value, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
	)
}

func skillSwitchRow(t style.Theme, id, label string, on, disabled bool, set func(bool)) element.Node {
	return component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
		component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: id, Disabled: disabled},
				Value: state.Bind(on, set),
			},
		}),
	)
}

func capSkillTextArea(t style.Theme, id, label, placeholder, value string, focus, disabled bool, minRows, maxRows int, submitOnEnter bool, set func(string), submit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		kit.AutoTextArea(kit.AutoTextAreaProps{
			ID:            id,
			Value:         state.Bind(value, set),
			Placeholder:   placeholder,
			MinRows:       minRows,
			MaxRows:       maxRows,
			SubmitOnEnter: submitOnEnter,
			AutoFocus:     focus,
			Disabled:      disabled,
			InModal:       true,
			OnSubmit:      func(string) { submit() },
		}),
	)
}

func skillField(t style.Theme, id, label, placeholder, value string, focus, disabled bool, set func(string), submit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        id,
						Width:     style.Full,
						Material:  style.Panel,
						Elevation: style.Flat,
						AutoFocus: focus,
						Disabled:  disabled,
					},
					Value: state.Bind(value, set),
				},
				Placeholder: placeholder,
				OnSubmit:    func(string) { submit() },
			},
		}),
	)
}

type skillShowData struct {
	Loaded  bool
	Resp    *skillsv1.ShowResponse
	Err     string
	Files   []*skillsv1.FileDiff
	DiffErr string
	Diffed  bool
}

// skillShowDialog shows one installed skill, its changes and the actions its source allows.
var skillShowDialog = component.New(func(c *state.Ctx, p skillDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	data, setData := state.UseState(c, skillShowData{})
	showDiff, setShowDiff := state.UseState(c, false)
	pyBusy, setPyBusy := state.UseState(c, "")
	pyStatus, setPyStatus := state.UseState(c, "")
	pyErr, setPyErr := state.UseState(c, "")
	pyCancelRef := state.UseRef[context.CancelFunc](c, nil)
	name := p.Dlg.Name

	state.UseEffect(c, func() state.Cleanup {
		return func() {
			if cancel := pyCancelRef.Current; cancel != nil {
				cancel()
				pyCancelRef.Current = nil
			}
		}
	}, state.OnMount)

	installPythonSet := func(setName, setTitle string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Packages == nil || pyBusy != "" {
			return
		}
		if prev := pyCancelRef.Current; prev != nil {
			prev()
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Minute)
		pyCancelRef.Current = cancel
		setPyBusy(setName)
		setPyStatus("Installing " + setTitle + "...")
		setPyErr("")
		go func() {
			defer cancel()
			stream, err := svcs.Packages.Install(bg, &packagesv1.InstallRequest{Names: []string{setName}})
			if err != nil {
				if bg.Err() == nil {
					setPyBusy("")
					setPyErr(rt.DescribeError(err).Message)
				}
				return
			}
			defer stream.Close()
			var doneEv *packagesv1.Done
			var refusal string
			for {
				ev, rerr := stream.Receive()
				if rerr == io.EOF {
					break
				}
				if rerr != nil {
					if bg.Err() == nil {
						setPyBusy("")
						setPyErr(rt.DescribeError(rerr).Message)
					}
					return
				}
				switch k := ev.GetKind().(type) {
				case *packagesv1.Event_Progress:
					if txt := strings.TrimSpace(k.Progress.GetText()); txt != "" {
						setPyStatus(txt)
					}
				case *packagesv1.Event_Line:
					if txt := strings.TrimSpace(k.Line.GetText()); txt != "" {
						setPyStatus(txt)
					}
				case *packagesv1.Event_Refusal:
					refusal = k.Refusal
				case *packagesv1.Event_Done:
					doneEv = k.Done
				}
			}
			if bg.Err() != nil {
				return
			}
			setPyBusy("")
			setPyStatus("")
			if refusal != "" {
				setPyErr(refusal)
				return
			}
			if doneEv == nil || !doneEv.GetOk() {
				msg := "Installation failed."
				if doneEv != nil {
					if doneEv.GetError() != "" {
						msg = doneEv.GetError()
					} else if len(doneEv.GetFailed()) > 0 {
						var parts []string
						for _, f := range doneEv.GetFailed() {
							parts = append(parts, strings.TrimSpace(f.GetName()+": "+f.GetDetail()))
						}
						msg = strings.Join(parts, "; ")
					}
				}
				setPyErr(msg)
				return
			}
			p.notice("Installed " + setTitle)
			p.changed()
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Skills == nil {
			setData(skillShowData{Loaded: true, Err: "Disconnected from server"})
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Skills.Show(bg, &skillsv1.ShowRequest{Scope: p.scope(), Name: name, Surface: icebath.KindTUI})
			next := skillShowData{Loaded: true, Resp: resp, Err: rt.DescribeError(err).Message}
			if err == nil && resp.GetSkill().GetModified() {
				diff, derr := svcs.Skills.Diff(bg, &skillsv1.DiffRequest{Scope: p.scope(), Name: name})
				next.Files, next.DiffErr, next.Diffed = diff.GetFiles(), rt.DescribeError(derr).Message, true
			}
			if bg.Err() != context.Canceled {
				setData(next)
			}
		}()
		return cancel
	}, state.On(p.Runtime, name, p.List))

	sk := data.Resp.GetSkill()
	reset := func(restore bool) {
		p.run(time.Minute, func(bg context.Context, svcs *rt.Services) (string, error) {
			resp, err := svcs.Skills.Reset(bg, &skillsv1.ResetRequest{Scope: p.scope(), Name: name, Restore: restore})
			if err != nil {
				return "", err
			}
			p.changed()
			setShowDiff(false)
			return strings.Join(append([]string{resp.GetMessage()}, resp.GetSynced().GetProblems()...), " "), nil
		})
	}

	var body []element.Node
	switch {
	case !data.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading skill..."))
	case data.Err != "":
		body = append(body, renderSkillBanner(t, style.Danger, data.Err))
	case showDiff:
		if data.DiffErr != "" {
			body = append(body, renderSkillBanner(t, style.Danger, data.DiffErr))
		} else if len(data.Files) == 0 {
			body = append(body, component.Text("No changes from the built-in version", style.Style{FG: t.FGSecondary}))
		}
		for _, f := range data.Files {
			if f.GetDiff() == "" {
				body = append(body, kit.ListRow(t, f.GetPath(), f.GetStatus(), ""))
				continue
			}
			body = append(body, renderSkillDiff(t, f.GetPath(), f.GetDiff()))
		}
	default:
		if note := data.Resp.GetSetupNote(); note != "" {
			body = append(body, renderSkillBanner(t, style.Warning, note))
		}
		if note := data.Resp.GetBlueprintError(); note != "" {
			body = append(body, renderSkillBanner(t, style.Warning, note))
		}
		src := strings.ReplaceAll(sk.GetSource(), "_", " ")
		if sk.GetTrust() != "" && sk.GetTrust() != sk.GetSource() {
			src += " · " + sk.GetTrust()
		}
		flags := capSkillStatusFlags(sk)
		command := sk.GetCommandNote()
		if sk.GetCommand() != "" {
			command = "/" + sk.GetCommand()
		}
		usage := ""
		if sk.GetUseCount()+sk.GetViewCount()+sk.GetPatchCount() > 0 {
			usage = fmt.Sprintf("%s · %s · %s", skillCount(int(sk.GetUseCount()), "use"), skillCount(int(sk.GetViewCount()), "view"), skillCount(int(sk.GetPatchCount()), "edit"))
		}
		location := data.Resp.GetDir()
		if location == "" {
			location = sk.GetPath()
		}
		readiness := ""
		switch data.Resp.GetReadiness() {
		case "available":
			readiness = "Ready"
		case "setup_needed":
			readiness = "Setup needed"
		case "unsupported":
			readiness = "Unsupported"
		default:
			readiness = data.Resp.GetReadiness()
		}
		lastAct := curatorAgo(sk.GetLastActivity())
		var python []string
		var missingPy []*skillsv1.PythonSet
		for _, set := range sk.GetPythonSets() {
			lbl := set.GetTitle() + " (not installed)"
			if set.GetInstalled() {
				lbl = set.GetTitle()
			} else if set.GetUnsupported() != "" {
				lbl = set.GetTitle() + " (" + set.GetUnsupported() + ")"
			} else {
				missingPy = append(missingPy, set)
			}
			python = append(python, lbl)
		}
		bp := data.Resp.GetBlueprint()
		bpMode := ""
		if bp.GetNoAgent() {
			bpMode = "Direct script (no agent)"
		}
		bpModel := strings.TrimSpace(strings.TrimPrefix(bp.GetProvider()+" / "+bp.GetModel(), " / "))
		bpModel = strings.TrimSuffix(bpModel, " /")
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			skillFact(t, "Status", strings.Join(flags, " · ")),
			skillFact(t, "Readiness", readiness),
			skillFact(t, "Source", src),
			skillFact(t, "Command", command),
			skillFact(t, "Usage", usage),
			skillFact(t, "Last used", lastAct),
			skillFact(t, "Location", location),
			skillFact(t, "Files", strings.Join(data.Resp.GetFiles(), ", ")),
			skillFact(t, "Tags", strings.Join(data.Resp.GetTags(), ", ")),
			skillFact(t, "Related", strings.Join(data.Resp.GetRelated(), ", ")),
			skillFact(t, "Python", strings.Join(python, ", ")),
			skillFact(t, "Schedule", bp.GetSchedule()),
			skillFact(t, "Deliver", bp.GetDeliver()),
			skillFact(t, "Mode", bpMode),
			skillFact(t, "Model", bpModel),
			skillFact(t, "Toolsets", strings.Join(bp.GetToolsets(), ", ")),
			skillFact(t, "Prompt", bp.GetPrompt()),
		))
		if len(missingPy) > 0 && p.Runtime.Services() != nil && p.Runtime.Services().Packages != nil {
			var pyRows []element.Node
			for _, ps := range missingPy {
				set := ps
				lbl := "Install"
				if pyBusy == set.GetName() {
					lbl = "Installing..."
				}
				pyRows = append(pyRows, kit.DotListRow(t, t.Warning, set.GetTitle(), "missing Python set", "",
					kit.SecondaryBtn("skill-py-install-"+set.GetName(), lbl, style.Primary, func() {
						installPythonSet(set.GetName(), set.GetTitle())
					}),
				))
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, pyRows...))
		}
		if pyBusy != "" && pyStatus != "" {
			body = append(body, kit.LoadingRow(t, pyStatus))
		}
		if pyErr != "" {
			body = append(body, renderSkillBanner(t, style.Danger, pyErr))
		}
		var findings []element.Node
		for _, f := range data.Resp.GetFindings() {
			dot := t.Warning
			if strings.EqualFold(f.GetSeverity(), "error") || strings.EqualFold(f.GetSeverity(), "high") {
				dot = t.Danger
			}
			findings = append(findings, kit.StatusRow(dot, t.FG, f.GetMessage()))
		}
		if len(findings) > 0 {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, findings...))
		}
		if content := strings.TrimSpace(data.Resp.GetContent()); content != "" {
			body = append(body, kit.Hairline(t, 1), component.Markdown(component.MarkdownProps{
				Props:    component.Props{Width: style.Full},
				Content:  stripSkillFrontmatter(content),
				WrapCode: true,
			}))
		}
		if !sk.GetEssential() && len(p.List.GetSurfaces()) > 0 {
			var surfRows []element.Node
			disabledOn := sk.GetDisabledOn()
			for _, sf := range p.List.GetSurfaces() {
				surf := sf
				surfName := surf.GetName()
				surfTitle := surf.GetTitle()
				if surfTitle == "" {
					surfTitle = surfName
				}
				surfOn := sk.GetEnabled() && !slices.Contains(disabledOn, surfName)
				surfRows = append(surfRows, skillSwitchRow(t, "skill-surface-"+surfName, surfTitle, surfOn, !sk.GetEnabled(), func(on bool) {
					p.run(15*time.Second, func(bg context.Context, svcs *rt.Services) (string, error) {
						resp, err := svcs.Skills.Toggle(bg, &skillsv1.ToggleRequest{
							Scope:   p.scope(),
							Names:   []string{name},
							Enabled: on,
							Surface: surfName,
						})
						if err != nil {
							return "", err
						}
						p.changed()
						return resp.GetSaid(), nil
					})
				}))
			}
			if len(surfRows) > 0 {
				body = append(body, kit.GroupCard(t, "Available in", "", nil, surfRows...))
			}
		}
	}

	var left, actions []element.Node
	if sk.GetSource() == "hub" {
		left = append(left, kit.SecondaryBtn("skill-uninstall", "Uninstall", style.Danger, func() {
			p.OnConfirm(&capConfirmAction{
				ID:      "skill-uninstall-confirm",
				Title:   "Uninstall " + name + "?",
				Message: "This deletes the skill's folder from this profile.",
				Label:   "Uninstall",
				Run: func() {
					p.run(time.Minute, func(bg context.Context, svcs *rt.Services) (string, error) {
						resp, err := svcs.Skills.Uninstall(bg, &skillsv1.UninstallRequest{Scope: p.scope(), Name: name})
						if err != nil {
							return "", err
						}
						if resp.GetOk() {
							p.close()
							p.changed()
						}
						return resp.GetMessage(), nil
					})
				},
			})
		}))
		actions = append(actions,
			kit.SecondaryBtn("skill-audit", "Audit", style.ToneAuto, func() { p.OnOpen(skillDialog{Kind: skillDialogAudit, Name: name}) }),
			kit.SecondaryBtn("skill-update", "Update", style.Primary, func() { p.OnOpen(skillDialog{Kind: skillDialogUpdate, Name: name}) }),
		)
	}
	if data.Diffed {
		lbl := "View changes"
		if showDiff {
			lbl = "View skill"
		}
		left = append(left, kit.SecondaryBtn("skill-restore", "Restore", style.Danger, func() {
			p.OnConfirm(&capConfirmAction{
				ID:      "skill-restore-confirm",
				Title:   "Restore " + name + "?",
				Message: "This replaces your copy with the built-in version. Your changes are lost.",
				Label:   "Restore",
				Run:     func() { reset(true) },
			})
		}))
		actions = append(actions,
			kit.SecondaryBtn("skill-reset", "Track updates", style.ToneAuto, func() { reset(false) }),
			kit.SecondaryBtn("skill-diff", lbl, style.Primary, func() { setShowDiff(!showDiff) }),
		)
	}
	if dir := data.Resp.GetDir(); dir != "" && (sk.GetSource() == "local" || sk.GetSource() == "create_dir" || sk.GetSource() == "project" || sk.GetSource() == "external") {
		actions = append(actions, kit.SecondaryBtn("skill-publish", "Publish", style.ToneAuto, func() {
			p.OnOpen(skillDialog{Kind: skillDialogPublish, Name: name, Path: dir})
		}))
	}
	actions = append([]element.Node{kit.SecondaryBtn("skill-show-close", "Close", style.ToneAuto, p.close)}, actions...)
	var footer element.Node
	if len(left) > 0 {
		footer = component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, left...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "skill-dialog",
		Title:      name,
		Subtitle:   sk.GetDescription(),
		MaxWidth:   96,
		OnClose:    p.close,
		FooterLeft: footer,
		Actions:    actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

func capSkillStatusFlags(sk *skillsv1.Skill) []string {
	var flags []string
	shown := strings.TrimSpace(sk.GetShown())
	st := strings.TrimSpace(sk.GetState())
	switch {
	case strings.EqualFold(shown, "On") && (st == "" || strings.EqualFold(st, "active")):
		flags = append(flags, "Enabled")
	case strings.EqualFold(shown, "Off") && (st == "" || strings.EqualFold(st, "disabled") || strings.EqualFold(st, "off")):
		flags = append(flags, "Disabled")
	default:
		if shown != "" {
			flags = append(flags, shown)
		}
		if st != "" && !strings.EqualFold(st, shown) {
			flags = append(flags, st)
		}
	}
	if sk.GetModified() {
		flags = append(flags, "modified")
	}
	if sk.GetPinned() {
		flags = append(flags, "pinned")
	}
	if sk.GetLocked() {
		flags = append(flags, "locked")
	}
	return flags
}

func stripSkillFrontmatter(content string) string {
	if rest, ok := strings.CutPrefix(content, "---\n"); ok {
		if _, body, found := strings.Cut(rest, "\n---\n"); found {
			return strings.TrimSpace(body)
		}
	}
	return content
}

func renderSkillDiff(t style.Theme, file, patch string) element.Node {
	if !strings.Contains(patch, "@@") {
		return component.Text(patch, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord})
	}
	return component.DiffView(component.DiffViewProps{
		Props:    component.Props{Width: style.Full, BG: kit.CodeEditorBG(t), FlexShrink: style.Off},
		FileName: file,
		Patch:    patch,
		WordDiff: true,
	})
}

// skillHubDialog previews a registry skill before it is installed.
var skillHubDialog = component.New(func(c *state.Ctx, p skillDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	run, start, _ := useSkillRun(c, p.Runtime)
	found, setFound := state.UseState[*skillsv1.InspectResponse](c, nil)
	sk := p.Dlg.Hub

	state.UseEffect(c, func() state.Cleanup {
		start(func(ctx context.Context, svcs *rt.Services, onLine func(*skillsv1.Line)) error {
			stream, err := svcs.Skills.Inspect(ctx, &skillsv1.InspectRequest{Scope: p.scope(), Identifier: sk.GetIdentifier()})
			if err != nil {
				return err
			}
			resp, err := readSkillStream(stream, onLine)
			if err == nil {
				setFound(resp)
			}
			return err
		})
		return nil
	}, state.OnMount)

	meta := sk
	if found.GetSkill() != nil {
		meta = found.GetSkill()
	}
	body := []element.Node{component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		skillFact(t, "Source", hubSkillMeta(meta)),
		skillFact(t, "Identifier", meta.GetIdentifier()),
		skillFact(t, "Repository", meta.GetRepo()),
		skillFact(t, "Category", meta.GetCategory()),
		skillFact(t, "Tags", strings.Join(meta.GetTags(), ", ")),
		skillFact(t, "Details", strings.Join(meta.GetDetails(), "\n")),
	)}
	if preview := strings.TrimSpace(found.GetPreview()); preview != "" {
		body = append(body, kit.Hairline(t, 1), component.Markdown(component.MarkdownProps{
			Props:    component.Props{Width: style.Full},
			Content:  preview,
			WrapCode: true,
		}))
	} else {
		body = append(body, renderSkillLog(t, run, "Loading preview...")...)
		if run.Done && run.Err == "" {
			body = append(body, component.Text("No preview available", style.Style{FG: t.FGSecondary}))
		}
	}
	lbl := "Install"
	if sk.GetInstalled() {
		lbl = "Reinstall"
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "skill-hub-dialog",
		Title:    meta.GetName(),
		Subtitle: meta.GetDescription(),
		MaxWidth: 96,
		OnClose:  p.close,
		Actions: []element.Node{
			kit.PrimaryBtn("skill-hub-install", lbl, style.Primary, func() {
				p.OnOpen(skillDialog{Kind: skillDialogInstall, Name: sk.GetName(), Identifier: sk.GetIdentifier(), Source: sk.GetSource()})
			}),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// skillReviewDialog shows a pending skill change as a diff to approve, reject or edit.
var skillReviewDialog = component.New(func(c *state.Ctx, p skillDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	write, setWrite := state.UseState(c, p.Dlg.Write)
	editing, setEditing := state.UseState(c, false)
	ops, setOps := state.UseState(c, p.Dlg.Write.GetOperations())
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")

	call := func(fn func(context.Context, *rt.Services) error) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Skills == nil {
			setErrMsg("Disconnected from server")
			return
		}
		if busy {
			return
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			err := fn(bg, svcs)
			setBusy(false)
			setErrMsg(rt.DescribeError(err).Message)
		}()
	}
	answer := func(approve bool) {
		call(func(bg context.Context, svcs *rt.Services) error {
			resp, err := svcs.Skills.Answer(bg, &skillsv1.AnswerRequest{Scope: p.scope(), Id: write.GetId(), Approve: approve})
			if err != nil {
				return err
			}
			p.notice(resp.GetMessage())
			p.close()
			p.changed()
			return nil
		})
	}
	revise := func() {
		call(func(bg context.Context, svcs *rt.Services) error {
			resp, err := svcs.Skills.Revise(bg, &skillsv1.ReviseRequest{Scope: p.scope(), Id: write.GetId(), Operations: ops})
			if err != nil {
				return err
			}
			setWrite(resp.GetWrite())
			setOps(resp.GetWrite().GetOperations())
			setEditing(false)
			p.OnReload()
			return nil
		})
	}

	created := ""
	if write.GetCreated() != nil {
		created = write.GetCreated().AsTime().Local().Format("2006-01-02 15:04")
	}
	body := []element.Node{component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		skillFact(t, "Change", skillWriteMeta(write)),
		skillFact(t, "Created", created),
		skillFact(t, "Reason", write.GetReason()),
	)}
	if errMsg != "" {
		body = append(body, renderSkillBanner(t, style.Danger, errMsg))
	}
	var actions []element.Node
	if editing {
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
							ID:        "skill-review-editor",
							Width:     style.Full,
							BG:        editorBG,
							Border:    style.Border{Frame: style.FrameNone},
							AutoFocus: true,
							When:      still,
						},
						Value: state.Bind(ops, setOps),
					},
				},
				Lines:          component.Lines{LineNumbers: true},
				Rows:           10,
				MaxRows:        20,
				ActiveLine:     true,
				ExternalEditor: true,
			}),
		))
		actions = append(actions,
			kit.SecondaryBtn("skill-review-cancel", "Cancel", style.ToneAuto, func() {
				setOps(write.GetOperations())
				setErrMsg("")
				setEditing(false)
			}),
			kit.PrimaryBtn("skill-review-save", "Save", style.Primary, revise),
		)
	} else {
		if diff := strings.TrimRight(write.GetDiff(), "\n"); diff != "" {
			body = append(body, renderSkillDiff(t, "", diff))
		}
		actions = append(actions,
			kit.SecondaryBtn("skill-review-edit", "Edit", style.ToneAuto, func() { setEditing(true) }),
			kit.SecondaryBtn("skill-review-reject", "Reject", style.Danger, func() { answer(false) }),
			kit.PrimaryBtn("skill-review-approve", "Approve", style.Primary, func() { answer(true) }),
		)
	}
	if busy {
		actions = []element.Node{component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}})}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "skill-review-dialog",
		Title:    "Pending change · " + skillWriteTitle(write),
		Subtitle: write.GetSummary(),
		MaxWidth: 96,
		OnClose:  p.close,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// discardStagedSkill drops a staged install that was not confirmed.
func discardStagedSkill(p skillsPanelProps, id string) {
	svcs := p.Runtime.Services()
	if id == "" || svcs == nil || svcs.Skills == nil {
		return
	}
	go func() {
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		defer cancel()
		if _, err := svcs.Skills.Discard(bg, &skillsv1.DiscardRequest{Scope: p.scope(), Id: id}); err != nil {
			p.notice(rt.DescribeError(err).Message)
		}
	}()
}

type skillInstallState struct {
	Outcome   skillsv1.Outcome
	Pending   *skillsv1.Pending
	Forceable bool
}

// skillInstallDialog downloads and scans a skill, then installs it once the user confirms.
var skillInstallDialog = component.New(func(c *state.Ctx, p skillDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	run, start, stop := useSkillRun(c, p.Runtime)
	ident, setIdent := state.UseState(c, p.Dlg.Identifier)
	name, setName := state.UseState(c, "")
	category, setCategory := state.UseState(c, "")
	res, setRes := state.UseState(c, skillInstallState{})
	heldRef := state.UseRef(c, "")

	finish := func(next skillInstallState) {
		setRes(next)
		if next.Outcome == skillsv1.Outcome_OUTCOME_INSTALLED {
			p.changed()
		}
	}
	stage := func(reinstall, force bool) {
		id := strings.TrimSpace(ident)
		if id == "" || run.Busy {
			return
		}
		source := ""
		if id == p.Dlg.Identifier {
			source = p.Dlg.Source
		}
		setRes(skillInstallState{})
		start(func(ctx context.Context, svcs *rt.Services, onLine func(*skillsv1.Line)) error {
			stream, err := svcs.Skills.Stage(ctx, &skillsv1.StageRequest{
				Scope: p.scope(), Identifier: id, Name: strings.TrimSpace(name), Source: source, Reinstall: reinstall, Force: force,
			})
			if err != nil {
				return err
			}
			resp, err := readSkillStream(stream, onLine)
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				discardStagedSkill(p.skillsPanelProps, resp.GetPending().GetId())
				return ctx.Err()
			}
			if resp.GetOutcome() == skillsv1.Outcome_OUTCOME_STAGED {
				heldRef.Current = resp.GetPending().GetId()
				setCategory(resp.GetPending().GetCategory())
			}
			finish(skillInstallState{Outcome: resp.GetOutcome(), Pending: resp.GetPending(), Forceable: resp.GetForceable()})
			return nil
		})
	}
	commit := func() {
		id := res.Pending.GetId()
		heldRef.Current = ""
		start(func(ctx context.Context, svcs *rt.Services, onLine func(*skillsv1.Line)) error {
			stream, err := svcs.Skills.Commit(ctx, &skillsv1.CommitRequest{Scope: p.scope(), Id: id, Category: category})
			if err != nil {
				return err
			}
			resp, err := readSkillStream(stream, onLine)
			if err == nil {
				finish(skillInstallState{Outcome: resp.GetOutcome()})
			}
			return err
		})
	}
	state.UseEffect(c, func() state.Cleanup {
		if p.Dlg.Identifier != "" {
			stage(false, false)
		}
		return func() { discardStagedSkill(p.skillsPanelProps, heldRef.Current) }
	}, state.OnMount)

	settled := run.Done && run.Err == ""
	staged := settled && res.Outcome == skillsv1.Outcome_OUTCOME_STAGED
	needsName := settled && res.Outcome == skillsv1.Outcome_OUTCOME_NEEDS_NAME
	installed := settled && res.Outcome == skillsv1.Outcome_OUTCOME_INSTALLED
	again := func() { stage(false, false) }

	var body []element.Node
	if p.Dlg.Identifier == "" && !staged && !installed {
		body = append(body, skillField(t, "skill-install-id", "Skill name, owner/repo/path, SKILL.md URL, or folder on the server", "owner/repo/skill", ident, true, run.Busy, setIdent, again))
	}
	body = append(body, renderSkillLog(t, run, "Downloading and scanning...")...)

	var actions []element.Node
	if run.Busy {
		actions = append(actions, kit.SecondaryBtn("skill-install-stop", "Stop", style.Danger, stop))
	}
	switch {
	case run.Busy:
	case staged:
		if res.Pending.GetAskCategory() && len(res.Pending.GetCategories()) > 0 {
			choices := []component.Choice[string]{{Item: component.Item{Label: "None"}, Value: ""}}
			for _, cat := range res.Pending.GetCategories() {
				choices = append(choices, component.Choice[string]{Item: component.Item{Label: cat}, Value: cat})
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Category", style.Style{FG: t.FGSecondary}),
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "skill-install-category", Width: style.Full},
						Value: state.Bind(category, setCategory),
					},
					Choices: component.Choices[string]{Options: choices},
				}),
			))
		}
		if !res.Pending.GetOfficial() {
			body = append(body, renderSkillBanner(t, style.Warning, "Third-party skill. The agent follows its instructions and can run its scripts."))
		}
		actions = append(actions,
			kit.SecondaryBtn("skill-install-discard", "Discard", style.ToneAuto, p.close),
			kit.PrimaryBtn("skill-install-commit", "Install "+res.Pending.GetName(), style.Primary, commit),
		)
	case needsName:
		body = append(body, skillField(t, "skill-install-name", "Skill name", "my-skill", name, true, false, setName, again))
		actions = append(actions, kit.PrimaryBtn("skill-install-start", "Continue", style.Primary, again))
	case installed:
		body = append(body, renderSkillBanner(t, style.Success, "Skill installed"))
		actions = append(actions, kit.PrimaryBtn("skill-install-done", "Done", style.Primary, p.close))
	default:
		actions = append(actions, kit.SecondaryBtn("skill-install-close", "Close", style.ToneAuto, p.close))
		if settled && res.Outcome == skillsv1.Outcome_OUTCOME_UNSPECIFIED && res.Forceable {
			actions = append(actions, kit.PrimaryBtn("skill-install-again", "Reinstall", style.Primary, func() { stage(true, false) }))
			break
		}
		if settled && res.Outcome == skillsv1.Outcome_OUTCOME_FAILED && res.Forceable {
			actions = append(actions, kit.SecondaryBtn("skill-install-force", "Install anyway", style.Danger, func() {
				p.OnConfirm(&capConfirmAction{
					ID:      "skill-install-force-confirm",
					Title:   "Install despite scan warnings?",
					Message: "The scan found risky patterns in this skill. The agent follows its instructions and can run its scripts.",
					Label:   "Install anyway",
					Run:     func() { stage(true, true) },
				})
			}))
		}
		lbl := "Download"
		if run.Done || len(run.Lines) > 0 {
			lbl = "Retry"
		}
		actions = append(actions, kit.PrimaryBtn("skill-install-start", lbl, style.Primary, again))
	}
	title := "Install skill"
	if p.Dlg.Name != "" {
		title = "Install " + p.Dlg.Name
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "skill-install-dialog",
		Title:    title,
		MaxWidth: 88,
		OnClose:  p.close,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// skillTaskDialog updates or audits one hub skill, or all of them.
var skillTaskDialog = component.New(func(c *state.Ctx, p skillDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	run, start, stop := useSkillRun(c, p.Runtime)
	option, setOption := state.UseState(c, false)
	ok, setOK := state.UseState(c, false)
	name := p.Dlg.Name
	audit := p.Dlg.Kind == skillDialogAudit

	begin := func() {
		setOK(false)
		start(func(ctx context.Context, svcs *rt.Services, onLine func(*skillsv1.Line)) error {
			if audit {
				stream, err := svcs.Skills.Audit(ctx, &skillsv1.AuditRequest{Scope: p.scope(), Name: name, Deep: option})
				if err != nil {
					return err
				}
				resp, err := readSkillStream(stream, onLine)
				setOK(resp.GetOk())
				return err
			}
			stream, err := svcs.Skills.Update(ctx, &skillsv1.UpdateRequest{Scope: p.scope(), Name: name, Force: option})
			if err != nil {
				return err
			}
			resp, err := readSkillStream(stream, onLine)
			setOK(resp.GetOk())
			p.OnChecks(nil)
			p.changed()
			return err
		})
	}

	title, action, optLabel, busy := "Update", "Update", "Overwrite local changes", "Updating skills..."
	if audit {
		title, action, optLabel, busy = "Audit", "Run audit", "Analyze Python scripts", "Scanning skills..."
	}
	if name != "" {
		title += " " + name
	} else {
		title += " all hub skills"
	}
	body := []element.Node{skillSwitchRow(t, "skill-task-option", optLabel, option, run.Busy, setOption)}
	body = append(body, renderSkillLog(t, run, busy)...)
	if run.Done && run.Err == "" {
		switch {
		case !ok && audit:
			body = append(body, renderSkillBanner(t, style.Danger, "Audit did not finish"))
		case !ok:
			body = append(body, renderSkillBanner(t, style.Danger, "Some updates failed"))
		case len(run.Lines) == 0:
			body = append(body, renderSkillBanner(t, style.Success, "Finished"))
		}
	}

	var actions []element.Node
	if run.Busy {
		actions = append(actions, kit.SecondaryBtn("skill-task-stop", "Stop", style.Danger, stop))
	} else {
		actions = append(actions,
			kit.SecondaryBtn("skill-task-close", "Close", style.ToneAuto, p.close),
			kit.PrimaryBtn("skill-task-start", action, style.Primary, func() {
				if audit || !option {
					begin()
					return
				}
				p.OnConfirm(&capConfirmAction{
					ID:      "skill-update-confirm",
					Title:   "Overwrite local changes?",
					Message: "Updated skills lose any changes made in this profile.",
					Label:   "Update",
					Run:     begin,
				})
			}),
		)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "skill-task-dialog",
		Title:    title,
		MaxWidth: 88,
		OnClose:  p.close,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type skillTargetsData struct {
	Loaded  bool
	Targets []*skillsv1.PublishTarget
	Err     string
}

// skillPublishDialog publishes a local skill to a registry.
var skillPublishDialog = component.New(func(c *state.Ctx, p skillDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	run, start, stop := useSkillRun(c, p.Runtime)
	data, setData := state.UseState(c, skillTargetsData{})
	to, setTo := state.UseState(c, "")
	values, setValues := state.UseState(c, map[string]string{})
	ok, setOK := state.UseState(c, false)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Skills == nil {
			setData(skillTargetsData{Loaded: true, Err: "Disconnected from server"})
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Skills.PublishTargets(bg, &skillsv1.PublishTargetsRequest{Scope: p.scope()})
			if bg.Err() == context.Canceled {
				return
			}
			if tg := resp.GetTargets(); len(tg) > 0 {
				setTo(tg[0].GetName())
			}
			setData(skillTargetsData{Loaded: true, Targets: resp.GetTargets(), Err: rt.DescribeError(err).Message})
		}()
		return cancel
	}, state.OnMount)

	var target *skillsv1.PublishTarget
	var choices []component.Choice[string]
	for _, tg := range data.Targets {
		if tg.GetName() == to {
			target = tg
		}
		choices = append(choices, component.Choice[string]{Item: component.Item{Label: tg.GetTitle()}, Value: tg.GetName()})
	}
	ready := target != nil && target.GetLacks() == ""
	for _, ask := range target.GetAsks() {
		if ask.GetNeed() && strings.TrimSpace(values[ask.GetName()]) == "" {
			ready = false
		}
	}
	publish := func() {
		if !ready || run.Busy {
			return
		}
		sent := map[string]string{}
		for _, ask := range target.GetAsks() {
			if v := strings.TrimSpace(values[ask.GetName()]); v != "" {
				sent[ask.GetName()] = v
			}
		}
		setOK(false)
		start(func(ctx context.Context, svcs *rt.Services, onLine func(*skillsv1.Line)) error {
			stream, err := svcs.Skills.Publish(ctx, &skillsv1.PublishRequest{Scope: p.scope(), Path: p.Dlg.Path, To: target.GetName(), Values: sent})
			if err != nil {
				return err
			}
			resp, err := readSkillStream(stream, onLine)
			setOK(resp.GetOk())
			return err
		})
	}

	var body []element.Node
	switch {
	case !data.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading registries..."))
	case data.Err != "":
		body = append(body, renderSkillBanner(t, style.Danger, data.Err))
	case target == nil:
		body = append(body, component.Text("No registries available for publishing", style.Style{FG: t.FGSecondary}))
	default:
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Registry", style.Style{FG: t.FGSecondary}),
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "skill-publish-target", Width: style.Full, Disabled: run.Busy},
					Value: state.Bind(to, setTo),
				},
				Choices: component.Choices[string]{Options: choices},
			}),
			kit.TextOrNil(target.GetAbout(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		))
		if target.GetLacks() != "" {
			body = append(body, renderSkillBanner(t, style.Warning, target.GetLacks()))
		}
		for _, ask := range target.GetAsks() {
			key := ask.GetName()
			label := ask.GetTitle()
			if !ask.GetNeed() {
				label += " (optional)"
			}
			body = append(body, capSkillTextArea(t, "skill-publish-"+key, label, ask.GetAbout(), values[key], false, run.Busy, 1, 4, true, func(v string) {
				next := make(map[string]string, len(values)+1)
				for k, old := range values {
					next[k] = old
				}
				next[key] = v
				setValues(next)
			}, publish))
		}
	}
	body = append(body, renderSkillLog(t, run, "Scanning and publishing...")...)
	if run.Done && run.Err == "" {
		if ok {
			body = append(body, renderSkillBanner(t, style.Success, "Skill published"))
		} else {
			body = append(body, renderSkillBanner(t, style.Danger, "Skill not published"))
		}
	}

	var actions []element.Node
	if run.Busy {
		actions = append(actions, kit.SecondaryBtn("skill-publish-stop", "Stop", style.Danger, stop))
	} else {
		actions = append(actions, kit.SecondaryBtn("skill-publish-close", "Close", style.ToneAuto, p.close))
		if ready && !ok {
			actions = append(actions, kit.PrimaryBtn("skill-publish-start", "Publish", style.Primary, publish))
		}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "skill-publish-dialog",
		Title:    "Publish " + p.Dlg.Name,
		Subtitle: p.Dlg.Path,
		MaxWidth: 88,
		OnClose:  p.close,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// skillBundleDialog creates, edits or renames a skill bundle.
var skillBundleDialog = component.New(func(c *state.Ctx, p skillDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	old := p.Dlg.Bundle
	name, setName := state.UseState(c, old.GetName())
	about, setAbout := state.UseState(c, old.GetDescription())
	instruction, setInstruction := state.UseState(c, old.GetInstruction())
	picked, setPicked := state.UseState(c, old.GetSkills())
	errMsg, setErrMsg := state.UseState(c, "")

	save := func() {
		bname := strings.TrimSpace(name)
		if bname == "" {
			setErrMsg("Name is required.")
			return
		}
		if len(picked) == 0 {
			setErrMsg("Select at least one skill.")
			return
		}
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Skills == nil {
			setErrMsg("Disconnected from server")
			return
		}
		req := &skillsv1.SaveBundleRequest{
			Scope: p.scope(), Name: bname, Skills: picked, Description: strings.TrimSpace(about), Instruction: strings.TrimSpace(instruction),
		}
		if old != nil && bname == old.GetName() {
			req.Overwrite = true
		} else if old != nil {
			req.RenameFrom = old.GetName()
		}
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Skills.SaveBundle(bg, req)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			msg := "Saved /" + resp.GetBundle().GetSlug()
			if note := resp.GetBundle().GetCommandNote(); note != "" {
				msg += " · " + note
			}
			p.notice(msg)
			p.close()
			p.changed()
		}()
	}

	// Keep skills that are no longer installed in the list so they can be removed from the bundle.
	var options []component.Choice[string]
	listed := map[string]bool{}
	for _, sk := range p.List.GetSkills() {
		listed[sk.GetName()] = true
		options = append(options, component.Choice[string]{Item: component.Item{Label: sk.GetName()}, Value: sk.GetName()})
	}
	for _, sk := range old.GetSkills() {
		if !listed[sk] {
			options = append(options, component.Choice[string]{Item: component.Item{Label: sk + " (not installed)", ID: sk}, Value: sk})
		}
	}

	setNameClear := func(v string) {
		setErrMsg("")
		setName(v)
	}
	setAboutClear := func(v string) {
		setErrMsg("")
		setAbout(v)
	}
	setInstructionClear := func(v string) {
		setErrMsg("")
		setInstruction(v)
	}
	setPickedClear := func(v []string) {
		setErrMsg("")
		setPicked(v)
	}
	skillsH := 10
	if vp.H > 0 {
		skillsH = min(10, max(5, vp.H/4))
	}
	title := "New bundle"
	if old != nil {
		title = "Edit " + old.GetName()
	}
	body := []element.Node{
		skillField(t, "skill-bundle-name", "Name", "code-review", name, true, false, setNameClear, save),
		capSkillTextArea(t, "skill-bundle-about", "Description", "Optional", about, false, false, 1, 3, true, setAboutClear, save),
		capSkillTextArea(t, "skill-bundle-instruction", "Instruction for the model", "Optional", instruction, false, false, 1, 5, false, setInstructionClear, save),
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Skills", style.Style{FG: t.FGSecondary}),
			component.MultiSelect(component.MultiSelectProps[string]{
				Field: component.Field[[]string]{
					Props: component.Props{ID: "skill-bundle-skills", Width: style.Full, Height: style.Cells(skillsH), FlexShrink: style.Off},
					Value: state.Bind(picked, setPickedClear),
				},
				Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: true, Placeholder: "Filter skills..."}},
			}),
		),
	}
	if errMsg != "" {
		body = append(body, renderSkillBanner(t, style.Danger, errMsg))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "skill-bundle-dialog",
		Title:    title,
		MaxWidth: 68,
		OnClose:  p.close,
		Actions: []element.Node{
			kit.SecondaryBtn("skill-bundle-cancel", "Cancel", style.ToneAuto, p.close),
			kit.PrimaryBtn("skill-bundle-save", "Save", style.Primary, save),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type skillOptOutData struct {
	Loaded bool
	Resp   *skillsv1.OptOutResponse
	Err    string
}

// skillOptOutDialog turns built-in skills off and offers to remove the unmodified ones.
var skillOptOutDialog = component.New(func(c *state.Ctx, p skillDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	data, setData := state.UseState(c, skillOptOutData{})
	remove, setRemove := state.UseState(c, false)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Skills == nil {
			setData(skillOptOutData{Loaded: true, Err: "Disconnected from server"})
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Skills.OptOut(bg, &skillsv1.OptOutRequest{Scope: p.scope(), Out: true, Dry: true})
			if bg.Err() != context.Canceled {
				setData(skillOptOutData{Loaded: true, Resp: resp, Err: rt.DescribeError(err).Message})
			}
		}()
		return cancel
	}, state.OnMount)

	body := []element.Node{component.Text("New and updated built-in skills are no longer added to this profile.", style.Style{FG: t.FG, TextWrap: style.WrapWord})}
	switch {
	case !data.Loaded:
		body = append(body, kit.LoadingRow(t, "Checking built-in skills..."))
	case data.Err != "":
		body = append(body, renderSkillBanner(t, style.Danger, data.Err))
	default:
		if n := len(data.Resp.GetRemoved()); n > 0 {
			body = append(body, skillSwitchRow(t, "skill-optout-remove", "Also remove "+skillCount(n, "unmodified skill"), remove, false, setRemove))
			if remove {
				body = append(body, component.Text(strings.Join(data.Resp.GetRemoved(), ", "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
		}
		if remove && len(data.Resp.GetKept()) > 0 {
			var kept []element.Node
			for _, k := range data.Resp.GetKept() {
				kept = append(kept, kit.StatusRow(t.Warning, t.FG, "Kept "+k.GetName()+": "+k.GetReason()))
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, kept...))
		}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "skill-optout-dialog",
		Title:    "Turn off built-in skills?",
		MaxWidth: 68,
		OnClose:  p.close,
		Actions: []element.Node{
			kit.SecondaryBtn("skill-optout-cancel", "Cancel", style.ToneAuto, p.close),
			kit.PrimaryBtn("skill-optout-confirm", "Turn off", style.Danger, func() {
				p.close()
				p.run(time.Minute, func(bg context.Context, svcs *rt.Services) (string, error) {
					resp, err := svcs.Skills.OptOut(bg, &skillsv1.OptOutRequest{Scope: p.scope(), Out: true, Remove: remove})
					if err != nil {
						return "", err
					}
					p.changed()
					msg := resp.GetMessage()
					if n := len(resp.GetRemoved()); n > 0 {
						msg += " Removed " + skillCount(n, "skill") + "."
					}
					return msg, nil
				})
			}),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
