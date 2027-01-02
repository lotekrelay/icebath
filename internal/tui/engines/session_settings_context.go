package engines

import (
	"context"
	"fmt"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type contextUsageData struct {
	SessionID string
	Err       string
	View      *agentv1.ContextViewResponse
}

// ContextUsageDialogProps configures the context usage dialog.
type ContextUsageDialogProps struct {
	Runtime *rt.Runtime
	OnClose func()
}

// ContextUsageDialog breaks down what fills the open session's context window.
var ContextUsageDialog = component.New(func(c *state.Ctx, p ContextUsageDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	sess := state.Use(c, p.Runtime.SessionStore)
	data, setData := state.UseState(c, contextUsageData{})
	section, setSection := state.UseState(c, "summary")

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		sid := sess.SessionID
		if sid == "" || svcs == nil || svcs.Agent == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Agent.ContextView(bg, &agentv1.ContextViewRequest{SessionId: sid, All: true})
			if bg.Err() == context.Canceled {
				return
			}
			next := contextUsageData{SessionID: sid, View: resp}
			if err != nil {
				next.Err = rt.DescribeError(err).Message
			}
			setData(next)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, sess.SessionID, sess.Model, sess.Busy))

	line := func(name, note string, tokens int64) element.Node {
		return component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
			component.Text(name, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.TextOrNil(note, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			component.Text(formatTokenCount(tokens), style.Style{FG: t.FGSecondary, MinWidth: style.Cells(8), TextAlign: style.End, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		)
	}

	var body []element.Node
	var subHeader element.Node
	var dlgHeight style.Dimension
	subtitle := ""
	view := data.View
	switch {
	case sess.SessionID == "":
		body = append(body, kit.EmptyState(t, "No session open", "Open a session to see its context usage.", nil))
	case data.SessionID != sess.SessionID:
		body = append(body, kit.LoadingRow(t, "Loading context usage..."))
	case data.Err != "":
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	default:
		subtitle = view.GetModel()
		used := formatTokenCount(view.GetUsed()) + " tokens"
		if view.GetMax() > 0 {
			used = fmt.Sprintf("%s / %s tokens (%d%%)", formatTokenCount(view.GetUsed()), formatTokenCount(view.GetMax()), view.GetPercent())
		}
		if view.GetEstimated() {
			used += " · estimated"
		}
		switch view.GetWindowMarker() {
		case "pinned":
			used += " · custom context limit"
		case "fallback":
			used += " · estimated context limit"
		}
		head := []element.Node{component.Text(used, style.Style{FG: t.FG, Attrs: style.Bold, TextWrap: style.WrapWord})}
		if view.GetMax() > 0 {
			head = append(head, component.Progress(component.ProgressProps{
				Props: component.Props{Width: style.Full},
				Value: min(float64(view.GetUsed())/float64(view.GetMax()), 1),
			}))
		}
		subHeader = component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, head...),
			kit.SegmentedBar("ctxuse-tab", []kit.SegmentOption{
				{Label: "Summary", Value: "summary"},
				{Label: "Tools", Value: "tools"},
				{Label: "Skills", Value: "skills"},
				{Label: "Files", Value: "files"},
			}, section, setSection),
		)

		var rows []element.Node
		empty := ""
		switch section {
		case "tools":
			empty = "No tools in context"
			for _, s := range view.GetToolsets() {
				rows = append(rows, line(s.GetToolset(), kit.Plural(int(s.GetTools()), "tool", "tools"), s.GetSchemaTokens()))
			}
		case "skills":
			empty = "No skills in context"
			for _, s := range view.GetSkills() {
				note := ""
				if s.GetSkillTokens() > 0 {
					note = formatTokenCount(s.GetSkillTokens()) + " when loaded"
				}
				rows = append(rows, line(s.GetName(), note, s.GetIndexTokens()))
			}
		case "files":
			empty = "No context files found"
			for _, f := range view.GetContextFiles() {
				name := f.GetPath()
				if name == "" {
					name = f.GetLabel()
				}
				rows = append(rows, line(name, f.GetStatus(), f.GetTokens()))
			}
		default:
			empty = "Context is empty"
			total := view.GetEstimatedTotal()
			for _, cat := range view.GetCategories() {
				note := ""
				if total > 0 {
					note = fmt.Sprintf("%d%%", cat.GetTokens()*100/total)
				}
				rows = append(rows, line(cat.GetLabel(), note, cat.GetTokens()))
			}
		}
		if len(rows) == 0 {
			body = append(body, component.Text(empty, style.Style{FG: t.FGSecondary}))
		} else {
			var separated []element.Node
			for i, r := range rows {
				if i > 0 {
					separated = append(separated, kit.Hairline(t, 1))
				}
				separated = append(separated, r)
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, separated...))
		}
		if vp.H < kit.RoomyFrom {
			dlgHeight = sessionDialogHeight(vp)
		} else {
			dlgHeight = style.Cells(min(vp.H-8, 26))
		}
	}

	var content element.Node = component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...)
	if dlgHeight != 0 {
		content = kit.KeyedScrollBody("ctxuse-"+section, false, body...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "context-usage-dialog",
		Title:     "Context usage",
		Subtitle:  subtitle,
		SubHeader: subHeader,
		MaxWidth:  72,
		Height:    dlgHeight,
		OnClose:   p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("ctxuse-close", "Close", style.ToneAuto, p.OnClose),
		},
	}, content)
})

// formatTokenCount formats a token count as "842", "12.4k" or "1.2M".
func formatTokenCount(n int64) string {
	switch {
	case n >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1_000_000), ".0") + "M"
	case n >= 1_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1_000), ".0") + "k"
	}
	return fmt.Sprintf("%d", n)
}
