package engines

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	doctorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1"
	machinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/machine/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type doctorPanelData struct {
	Rev    uint64
	Loaded bool
	Err    string
	Facts  *machinev1.FactsResponse
	Checks *doctorv1.ChecksResponse
}

// DoctorPanelProps configures the server hardware and check list panel.
type DoctorPanelProps struct {
	Runtime      *rt.Runtime
	IncludeLive  bool
	Busy         bool
	OnToggleLive func(bool)
	OnRunCheck   func(name string)
}

// DoctorPanel shows the server host hardware and lists every diagnostic check.
var DoctorPanel = component.New(func(c *state.Ctx, p DoctorPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(doctorPanelData{}))
	data := state.Use(c, storeRef.Current)
	open, setOpen := state.UseState(c, false)
	filter, setFilter := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || (svcs.Machine == nil && svcs.Doctor == nil) {
			storeRef.Current.Set(doctorPanelData{Rev: 1, Loaded: true})
			return nil
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var facts *machinev1.FactsResponse
			var checks *doctorv1.ChecksResponse
			var factsErr, checksErr error
			if svcs.Machine != nil {
				wg.Go(func() { facts, factsErr = svcs.Machine.Facts(bg, &machinev1.FactsRequest{}) })
			}
			if svcs.Doctor != nil {
				wg.Go(func() { checks, checksErr = svcs.Doctor.Checks(bg, &doctorv1.ChecksRequest{Live: true}) })
			}
			wg.Wait()
			next := doctorPanelData{Rev: storeRef.Current.Get().Rev + 1, Loaded: true, Facts: facts, Checks: checks}
			var errs []string
			if factsErr != nil {
				errs = append(errs, rt.DescribeError(factsErr).Message)
			}
			if checksErr != nil {
				errs = append(errs, rt.DescribeError(checksErr).Message)
			}
			next.Err = strings.Join(errs, " · ")
			storeRef.Current.Set(next)
		}()
		return nil
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress, shell.Connected))

	if !data.Loaded {
		return kit.LoadingRow(t, "Loading server hardware...")
	}
	var rows []element.Node
	if data.Err != "" {
		rows = append(rows, kit.StatusRow(t.Danger, t.Danger, data.Err))
	}
	if m := data.Facts.GetMachine(); m != nil {
		osTxt := map[string]string{"linux": "Linux", "darwin": "macOS", "windows": "Windows"}[m.GetOsFamily()]
		if osTxt == "" {
			osTxt = m.GetOsFamily()
		}
		osParts := []string{strings.TrimSpace(osTxt + " " + m.GetOsRelease())}
		if m.GetWsl() {
			osParts = append(osParts, "WSL")
		}
		if m.GetContainer() {
			osParts = append(osParts, "container")
		}
		cpu := m.GetCpuModel()
		if cpu == "" {
			cpu = m.GetVendor()
		}
		if m.GetNativeArch() != "" {
			cpu = strings.TrimPrefix(cpu+" · "+m.GetNativeArch(), " · ")
		}
		mem := ""
		if m.RamGb != nil {
			mem = fmt.Sprintf("%d GB", m.GetRamGb())
		}
		gpu := map[string]string{"nvidia": "NVIDIA", "amd": "AMD", "intel": "Intel", "apple_silicon": "Apple Silicon", "none": "None"}[m.GetGpuClass()]
		if gpu == "" {
			gpu = "Unknown"
		}
		switch data.Facts.GetNvidiaPlatform() {
		case "rtx_spark":
			gpu += " RTX Spark"
		case "dgx_spark":
			gpu += " DGX Spark"
		}
		rows = append(rows, component.Col(component.Props{ID: "doctor-facts", Width: style.Full, Gap: 0, FlexShrink: style.Off},
			settingsFactRow(t, "OS", strings.Join(osParts, " · ")),
			settingsFactRow(t, "CPU", cpu),
			settingsFactRow(t, "Memory", mem),
			settingsFactRow(t, "GPU", gpu),
			settingsFactRow(t, "Language", data.Facts.GetLocale()),
		))
	}
	checks := data.Checks.GetChecks()
	if len(checks) > 0 {
		live := 0
		for _, ch := range checks {
			if ch.GetReach() == doctorv1.Reach_REACH_LIVE {
				live++
			}
		}
		meta := kit.Plural(len(checks), "check", "checks")
		if live > 0 {
			meta += fmt.Sprintf(" · %d live", live)
		}
		rows = append(rows, kit.ListRow(t, "Diagnostic checks", meta, "",
			kit.SecondaryBtn("doctor-checks", "View checks", style.ToneAuto, func() {
				setFilter("")
				setOpen(true)
			}),
		))
	}
	var nodes []element.Node
	if card := kit.GroupCard(t, "Server host", "", nil, rows...); card != nil {
		nodes = append(nodes, card)
	}

	if open {
		body := []element.Node{component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "doctor-checks-filter", Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
					Value: state.Bind(filter, setFilter),
				},
				Placeholder: fmt.Sprintf("Filter %s...", kit.Plural(len(checks), "check", "checks")),
			},
			Prefix: "⌕ ",
		})}
		if p.OnToggleLive != nil {
			body = append(body, kit.SettingRow(t, "Include live checks", "", "Allow running live network and provider checks.",
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "doctor-checks-live", Disabled: p.Busy},
						Value: state.Bind(p.IncludeLive, p.OnToggleLive),
					},
				}), false))
		}
		headerItems := len(body)
		q := strings.ToLower(strings.TrimSpace(filter))
		areaCount := 0
		for _, area := range data.Checks.GetAreas() {
			var lines []element.Node
			for _, ch := range checks {
				if ch.GetArea() != area.GetId() {
					continue
				}
				checkName := ch.GetName()
				title := ch.GetTitle()
				if title == "" {
					title = checkName
				}
				if q != "" && !strings.Contains(strings.ToLower(area.GetTitle()+" "+title+" "+checkName), q) {
					continue
				}
				var tags []string
				switch ch.GetReach() {
				case doctorv1.Reach_REACH_ONLINE:
					tags = append(tags, "online")
				case doctorv1.Reach_REACH_LIVE:
					tags = append(tags, "live")
				}
				if ch.GetClient() {
					tags = append(tags, "client")
				}
				var rightParts []element.Node
				if len(tags) > 0 {
					rightParts = append(rightParts, component.Text(strings.Join(tags, " · "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}))
				}
				if p.OnRunCheck != nil && checkName != "" {
					cn := checkName
					rightParts = append(rightParts, kit.PlainBtn("doctor-run-only-"+cn, "Run", t.Primary, true, func() {
						setOpen(false)
						p.OnRunCheck(cn)
					}))
				}
				lines = append(lines, component.Row(component.Props{Width: style.Full, Gap: 2, JustifyContent: style.SpaceBetween, AlignItems: style.Center, FlexShrink: style.Off},
					component.Text(title, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
					component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, rightParts...),
				))
			}
			if len(lines) == 0 {
				continue
			}
			if areaCount > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			areaCount++
			head := component.Text(area.GetTitle(), style.Style{FG: t.FGHighlight, Attrs: style.Bold})
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, append([]element.Node{head}, lines...)...))
		}
		if len(body) == headerItems {
			body = append(body, component.Text("No matching checks", style.Style{FG: t.FGSecondary}))
		}
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "doctor-checks-dialog",
			Title:    "Diagnostic checks",
			Subtitle: "Filter by area or run a single check.",
			MaxWidth: 72,
			OnClose:  func() { setOpen(false) },
			Actions:  []element.Node{kit.SecondaryBtn("doctor-checks-close", "Close", style.ToneAuto, func() { setOpen(false) })},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...)))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

// settingsFactRow renders one read-only label and value line, or nothing without a value.
func settingsFactRow(t style.Theme, label, value string) element.Node {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(14), TextWrap: style.WrapTruncate, FlexShrink: style.Off}),
		component.Text(value, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
	)
}
