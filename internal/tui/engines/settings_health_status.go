package engines

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	machinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/machine/v1"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type healthHostData struct {
	Rev    uint64
	Loaded bool
	Err    string
	Health *statusv1.HealthResponse
	Facts  *machinev1.FactsResponse
}

// HealthHostStatusPanelProps configures the merged server health, host hardware, and compact status cards on Health.
type HealthHostStatusPanelProps struct {
	Runtime      *rt.Runtime
	OnOpenDebug  func()
	OnOpenStatus func()
	OnNotice     func(string)
}

// HealthHostStatusPanel fetches server health, host hardware facts, and compact system status
// in parallel and renders them inline on the unified System -> Health page.
var HealthHostStatusPanel = component.New(func(c *state.Ctx, p HealthHostStatusPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(healthHostData{}))
	data := state.Use(c, storeRef.Current)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || (svcs.Status == nil && svcs.Machine == nil) {
			storeRef.Current.Set(healthHostData{Rev: storeRef.Current.Get().Rev + 1, Loaded: true})
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			var wg sync.WaitGroup
			var health *statusv1.HealthResponse
			var facts *machinev1.FactsResponse
			var healthErr, factsErr error
			if svcs.Status != nil {
				wg.Go(func() { health, healthErr = svcs.Status.Health(ctx, &statusv1.HealthRequest{}) })
			}
			if svcs.Machine != nil {
				wg.Go(func() { facts, factsErr = svcs.Machine.Facts(ctx, &machinev1.FactsRequest{}) })
			}
			wg.Wait()
			if ctx.Err() == context.Canceled {
				return
			}
			var errs []string
			if healthErr != nil {
				errs = append(errs, rt.DescribeError(healthErr).Message)
			}
			if factsErr != nil {
				errs = append(errs, rt.DescribeError(factsErr).Message)
			}
			storeRef.Current.Set(healthHostData{
				Rev:    storeRef.Current.Get().Rev + 1,
				Loaded: true,
				Err:    strings.Join(errs, " · "),
				Health: health,
				Facts:  facts,
			})
		}()
		return cancel
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress, shell.Connected))

	svcs := p.Runtime.Services()
	if svcs == nil {
		return nil
	}
	if !data.Loaded {
		return kit.LoadingRow(t, "Loading server and host status...")
	}

	var factRows []element.Node
	if data.Err != "" {
		factRows = append(factRows, kit.StatusRow(t.Danger, t.Danger, data.Err))
	}
	if h := data.Health; h != nil {
		mb := func(n int64) string { return kit.FormatBytes(n << 20) }
		srvVal := h.GetState()
		if h.GetVersion() != "" {
			srvVal += " · " + h.GetVersion()
		}
		factRows = append(factRows, settingsFactRow(t, "Server", srvVal))
		if mem := h.GetMemory(); mem != nil {
			var parts []string
			if mem.ResidentMb != nil {
				parts = append(parts, mb(mem.GetResidentMb())+" process")
			}
			if mem.SystemAvailableMb != nil && mem.SystemTotalMb != nil {
				parts = append(parts, fmt.Sprintf("%s free of %s", mb(mem.GetSystemAvailableMb()), mb(mem.GetSystemTotalMb())))
			}
			if len(parts) == 0 {
				parts = append(parts, mem.GetPressure())
			}
			factRows = append(factRows, settingsFactRow(t, "Memory", strings.Join(parts, " · ")))
		}
		if d := h.GetDisk(); d != nil {
			val := d.GetPressure()
			if d.FreeMb != nil && d.TotalMb != nil {
				val = fmt.Sprintf("%s free of %s", mb(d.GetFreeMb()), mb(d.GetTotalMb()))
			}
			if d.UsedPercent != nil {
				val += fmt.Sprintf(" · %.0f%% used", d.GetUsedPercent())
			}
			factRows = append(factRows, settingsFactRow(t, "Disk", val))
		}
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
		factRows = append(factRows,
			settingsFactRow(t, "OS", strings.Join(osParts, " · ")),
			settingsFactRow(t, "CPU", cpu),
			settingsFactRow(t, "GPU", gpu),
			settingsFactRow(t, "Language", data.Facts.GetLocale()),
		)
	}

	var headActs []element.Node
	if p.OnOpenStatus != nil && svcs.Status != nil {
		headActs = append(headActs, kit.SecondaryBtn("health-full-status", "Full status", style.ToneAuto, p.OnOpenStatus))
	}
	if p.OnOpenDebug != nil && svcs.Debug != nil {
		headActs = append(headActs, kit.SecondaryBtn("health-debug-bundle", "Debug bundle", style.ToneAuto, p.OnOpenDebug))
	}
	var headRight element.Node
	if len(headActs) == 1 {
		headRight = headActs[0]
	} else if len(headActs) > 1 {
		headRight = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, headActs...)
	}

	var nodes []element.Node
	if len(factRows) > 0 {
		nodes = append(nodes, kit.GroupCard(t, "Host", "", headRight,
			component.Col(component.Props{ID: "health-host-facts", Width: style.Full, Gap: 0, FlexShrink: style.Off}, factRows...),
		))
	}

	if len(nodes) == 0 {
		return nil
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})
