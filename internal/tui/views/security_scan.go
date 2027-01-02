package views

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	securityguidancev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// guidanceScanProps configures the code scan card.
type guidanceScanProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
}

// guidanceScanCard scans one file or pasted text for risky code patterns (SecurityGuidanceService.Scan).
var guidanceScanCard = component.New(func(c *state.Ctx, p guidanceScanProps) element.Node {
	t := state.Use(c, app.Theme)
	mode, setMode := state.UseState(c, "file")
	path, setPath := state.UseState(c, "")
	pasted, setPasted := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	result, setResult := state.UseState[*securityguidancev1.ScanResponse](c, nil)
	resultMode, setResultMode := state.UseState(c, "file")
	resultHint, setResultHint := state.UseState(c, "")
	seqRef := state.UseRef(c, &atomic.Uint64{})

	runScan := func() {
		if busy {
			return
		}
		scanMode := mode
		scanHint := strings.TrimSpace(path)
		req := &securityguidancev1.ScanRequest{Path: scanHint, Cwd: p.Runtime.CWD()}
		ready := req.Path != ""
		if scanMode == "text" {
			req.Text = pasted
			ready = strings.TrimSpace(pasted) != ""
		}
		svcs := p.Runtime.Services()
		if !ready || svcs == nil || svcs.SecurityGuidance == nil {
			return
		}
		seq := seqRef.Current.Add(1)
		setBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.SecurityGuidance.Scan(bg, req)
			if seqRef.Current.Load() != seq {
				return
			}
			setBusy(false)
			if err != nil {
				setResult(nil)
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setResultMode(scanMode)
			setResultHint(scanHint)
			setResult(resp)
		}()
	}

	hint := "File path to scan..."
	var textBox element.Node
	if mode == "text" {
		hint = "File name for language checks, such as app.py..."
		textBox = component.TextArea(component.TextAreaProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "sec-scan-text", Width: style.Full, Disabled: busy},
					Value: state.Bind(pasted, setPasted),
				},
				Placeholder: "Paste code to scan...",
				OnSubmit:    func(string) { runScan() },
			},
			Rows: 5,
		})
	}
	var scanRow []element.Node
	scanRow = append(scanRow, component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{ID: "sec-scan-input", FlexGrow: 1, FlexBasis: style.Zero, Disabled: busy},
				Value: state.Bind(path, setPath),
			},
			Placeholder: hint,
			OnSubmit:    func(string) { runScan() },
		},
	}))
	if busy {
		scanRow = append(scanRow, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
	} else {
		scanRow = append(scanRow, kit.SecondaryBtn("sec-scan-btn", "Scan", style.ToneAuto, runScan))
	}
	input := component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		textBox,
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center}, scanRow...),
	)
	modeBar := kit.SegmentedBar("sec-scan-mode", []kit.SegmentOption{
		{Label: "File", Value: "file"},
		{Label: "Text", Value: "text"},
	}, mode, func(next string) {
		if next != mode {
			seqRef.Current.Add(1)
			setBusy(false)
			setMode(next)
			setPath("")
			setResult(nil)
		}
	})
	rows := []element.Node{input}
	if result != nil {
		if resultMode == "text" {
			label := "Scanned snippet"
			hintName := strings.TrimSpace(resultHint)
			if hintName == "" {
				hintName = strings.TrimSpace(result.GetPath())
			}
			if hintName != "" {
				label = "Scanned snippet (" + filepath.Base(hintName) + ")"
			}
			rows = append(rows, component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		} else if pth := strings.TrimSpace(result.GetPath()); pth != "" {
			rows = append(rows, component.Text("Scanned: "+pth, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if len(result.GetFindings()) == 0 {
			rows = append(rows, kit.StatusRow(t.Success, t.FGSecondary, result.GetSaid()))
		}
		for _, f := range result.GetFindings() {
			rem := strings.TrimSpace(strings.TrimPrefix(f.GetReminder(), "⚠️ Security Warning: "))
			about := strings.TrimSpace(f.GetAbout())
			desc := rem
			if about != "" && !strings.Contains(strings.ToLower(rem), strings.ToLower(about)) {
				if desc != "" {
					desc = about + ". " + desc
				} else {
					desc = about
				}
			}
			fTitle := strings.TrimSpace(f.GetTitle())
			if fTitle == "" {
				fTitle = strings.ReplaceAll(strings.TrimSpace(f.GetName()), "_", " ")
			}
			rows = append(rows, kit.DotListRow(t, t.Warning, fTitle, "", desc))
		}
	}
	return kit.GroupCard(t, "Code scan", "", modeBar, rows...)
})
