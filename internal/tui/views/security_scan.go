package views

import (
	"context"
	"strings"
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

// guidanceScanProps configures the file scan card.
type guidanceScanProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
}

// guidanceScanCard scans one file for risky code patterns (SecurityGuidanceService.Scan).
var guidanceScanCard = component.New(func(c *state.Ctx, p guidanceScanProps) element.Node {
	t := state.Use(c, app.Theme)
	path, setPath := state.UseState(c, "")
	result, setResult := state.UseState[*securityguidancev1.ScanResponse](c, nil)

	runScan := func() {
		file := strings.TrimSpace(path)
		svcs := p.Runtime.Services()
		if file == "" || svcs == nil || svcs.SecurityGuidance == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.SecurityGuidance.Scan(bg, &securityguidancev1.ScanRequest{Path: file, Cwd: p.Runtime.CWD()})
			if err != nil {
				setResult(nil)
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setResult(resp)
		}()
	}

	rows := []element.Node{
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "sec-scan-input", FlexGrow: 1, FlexBasis: style.Zero},
						Value: state.Bind(path, setPath),
					},
					Placeholder: "Scan a file on the server for risky code...",
					OnSubmit:    func(string) { runScan() },
				},
			}),
			kit.SecondaryBtn("sec-scan-btn", "Scan", style.ToneAuto, runScan),
		),
	}
	if result != nil {
		if len(result.GetFindings()) == 0 {
			rows = append(rows, kit.StatusRow(t.Success, t.FGSecondary, result.GetSaid()))
		}
		for _, f := range result.GetFindings() {
			rows = append(rows, kit.DotListRow(t, t.Warning, f.GetTitle(), "", strings.TrimPrefix(f.GetReminder(), "⚠️ Security Warning: ")))
		}
	}
	return kit.GroupCard(t, "File scan", "", nil, rows...)
})
