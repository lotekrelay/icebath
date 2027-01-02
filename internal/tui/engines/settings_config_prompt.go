package engines

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	promptv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type promptSizeData struct {
	Rev      uint64
	Err      string
	Surfaces []*promptv1.Surface
	Surface  string
	Dir      string
	Size     *promptv1.SizeResponse
}

// PromptSizePanelProps configures the prompt size card.
type PromptSizePanelProps struct {
	Runtime *rt.Runtime
}

// PromptSizePanel shows how large a new session's prompt is on each client type.
var PromptSizePanel = component.New(func(c *state.Ctx, p PromptSizePanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(promptSizeData{Dir: p.Runtime.CWD()}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	dirDraft, setDirDraft := state.UseState(c, p.Runtime.CWD())
	showBreakdown, setShowBreakdown := state.UseState(c, false)

	updateData := func(fn func(*promptSizeData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	svcs := p.Runtime.Services()
	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Prompt == nil {
			return nil
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Prompt.Surfaces(bg, &promptv1.SurfacesRequest{})
			updateData(func(d *promptSizeData) {
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					return
				}
				d.Surfaces = resp.GetSurfaces()
				if d.Surface == "" {
					d.Surface = resp.GetCaller()
				}
			})
		}()
		return nil
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress))

	state.UseEffect(c, func() state.Cleanup {
		surface := data.Surface
		dir := data.Dir
		if surface == "" || svcs == nil || svcs.Prompt == nil {
			return nil
		}
		updateData(func(d *promptSizeData) { d.Size, d.Err = nil, "" })
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Prompt.Size(bg, &promptv1.SizeRequest{Directory: dir, Platform: surface})
			updateData(func(d *promptSizeData) {
				if d.Surface != surface || d.Dir != dir {
					return
				}
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					return
				}
				d.Size = resp
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress, data.Surface, data.Dir))

	if len(data.Surfaces) == 0 && data.Err == "" {
		return nil
	}
	choices := make([]component.Choice[string], 0, len(data.Surfaces))
	for _, s := range data.Surfaces {
		choices = append(choices, component.Choice[string]{Item: component.Item{Label: s.GetTitle()}, Value: s.GetName()})
	}
	applyDir := func() {
		next := strings.TrimSpace(dirDraft)
		updateData(func(d *promptSizeData) { d.Dir = next })
	}
	rows := []element.Node{
		kit.SettingRow(t, "Client", "", "Prompt size for new sessions on this client type.",
			kit.MarkTall(component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "prompt-surface", Width: style.Cells(26)},
					Value: state.Bind(data.Surface, func(next string) { updateData(func(d *promptSizeData) { d.Surface = next }) }),
				},
				Choices: component.Choices[string]{Options: choices},
			})), false),
		component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Project folder", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
				component.Text("Folder inspected for AGENTS.md and project context files. Leave blank for no project folder.", style.Style{FG: t.FGSecondary, MaxWidth: style.Cells(68), TextWrap: style.WrapWord}),
			),
			kit.MarkTall(component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "prompt-dir", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(24)},
							Value: state.Bind(dirDraft, setDirDraft),
						},
						Placeholder: "None",
						OnSubmit:    func(string) { applyDir() },
					},
				}),
				kit.SecondaryBtn("prompt-dir-apply", "Measure", style.ToneAuto, applyDir),
			)),
		),
	}
	value := func(s string) element.Node {
		return component.Text(s, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone})
	}
	switch {
	case data.Err != "":
		rows = append(rows, kit.StatusRow(t.Danger, t.Danger, data.Err))
	case data.Size == nil:
		rows = append(rows, kit.LoadingRow(t, "Measuring prompt..."))
	default:
		sz := data.Size
		rows = append(rows,
			kit.ListRow(t, "System prompt", kit.Plural64(sz.GetChars(), "char", "chars"), "", value(kit.FormatBytes(sz.GetBytes()))),
			kit.ListRow(t, "Tool schemas", kit.Plural64(sz.GetTools(), "tool", "tools"), "", value(kit.FormatBytes(sz.GetToolBytes()))),
		)
		if tiers := sz.GetTiers(); len(tiers) > 0 {
			var tierParts []string
			for _, tr := range tiers {
				tierParts = append(tierParts, fmt.Sprintf("%s: %s (%s)", tr.GetName(), kit.FormatBytes(tr.GetBytes()), kit.Plural64(tr.GetChars(), "char", "chars")))
			}
			rows = append(rows, kit.ListRow(t, "Cache tiers", "", strings.Join(tierParts, " · "), nil))
		}
		if cfs := sz.GetContextFiles(); len(cfs) > 0 {
			var cfNodes []element.Node
			for _, cf := range cfs {
				dot := t.FGSecondary
				switch cf.GetStatus() {
				case "loaded":
					dot = t.Success
				case "truncated", "flagged":
					dot = t.Warning
				case "blocked", "unreadable":
					dot = t.Danger
				}
				meta := cf.GetStatus()
				if cf.GetChars() > 0 || cf.GetTokens() > 0 {
					meta += fmt.Sprintf(" · %s · ~%s", kit.Plural64(cf.GetChars(), "char", "chars"), kit.Plural64(cf.GetTokens(), "token", "tokens"))
				}
				lbl := cf.GetLabel()
				if lbl == "" {
					lbl = cf.GetPath()
				}
				cfNodes = append(cfNodes, kit.DotListRow(t, dot, lbl, meta, cf.GetPath()))
			}
			rows = append(rows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				append([]element.Node{component.Text("Context files", style.Style{FG: t.FGHighlight, Attrs: style.Bold})}, cfNodes...)...,
			))
		}
		hasDetails := len(sz.GetSections()) > 0 || len(sz.GetToolsets()) > 0
		if hasDetails {
			lbl := "Show sections & toolsets"
			if showBreakdown {
				lbl = "Hide sections & toolsets"
			}
			rows = append(rows, kit.ListRow(t, "Breakdown",
				fmt.Sprintf("%s · %s", kit.Plural(len(sz.GetSections()), "section", "sections"), kit.Plural(len(sz.GetToolsets()), "toolset", "toolsets")),
				"",
				kit.SecondaryBtn("prompt-toggle-details", lbl, style.ToneAuto, func() { setShowBreakdown(!showBreakdown) }),
			))
		}
		if showBreakdown {
			if secs := sz.GetSections(); len(secs) > 0 {
				secNodes := []element.Node{component.Text("Prompt sections", style.Style{FG: t.FGHighlight, Attrs: style.Bold})}
				for _, sec := range secs {
					meta := kit.Plural64(sec.GetChars(), "char", "chars")
					if sec.GetTier() != "" {
						meta = sec.GetTier() + " · " + meta
					}
					secNodes = append(secNodes, kit.ListRow(t, sec.GetName(), meta, "", value(kit.FormatBytes(sec.GetBytes()))))
				}
				rows = append(rows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, secNodes...))
			}
			if tss := sz.GetToolsets(); len(tss) > 0 {
				tsNodes := []element.Node{component.Text("Toolsets", style.Style{FG: t.FGHighlight, Attrs: style.Bold})}
				for _, ts := range tss {
					tsNodes = append(tsNodes, kit.ListRow(t, ts.GetName(), kit.Plural64(ts.GetTools(), "tool", "tools"), "", value(kit.FormatBytes(ts.GetBytes()))))
				}
				rows = append(rows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, tsNodes...))
			}
		}
	}
	return kit.GroupCard(t, "Prompt size", data.Size.GetModel(), nil, rows...)
})
