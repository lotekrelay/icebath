package views

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	machinev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/machine/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/machine/v1/machinev1connect"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// machineView shows the host hardware, operating system, and battery.
func machineView() View {
	return View{
		Target: "machine", Title: "Machine",
		About: "See the host hardware, system, and battery",
		Group: GroupSystem, Words: "hardware computer cpu processor memory ram gpu graphics battery power charge os system locale",
		Render: func(open Open) m.Node { return machinePage(open) },
	}
}

// machineWord formats a detected OS or GPU identifier for display, replacing underscores with spaces for unknown values.
func machineWord(w *lang.Language, value string) string {
	switch value {
	case "linux":
		return "Linux"
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "nvidia":
		return "NVIDIA"
	case "amd":
		return "AMD"
	case "intel":
		return "Intel"
	case "apple_silicon":
		return "Apple silicon"
	case "rtx_spark":
		return "RTX Spark"
	case "dgx_spark":
		return "DGX Spark"
	case "none":
		return w.T("None found")
	}
	return strings.ReplaceAll(value, "_", " ")
}

// machineKind formats the detected machine kind, falling back to a generic label when unspecified.
func machineKind(w *lang.Language, kind string) string {
	switch kind {
	case "", "computer":
		return w.T("Computer")
	}
	return kind
}

// machineGraphics formats the detected GPU maker and NVIDIA hardware class.
func machineGraphics(w *lang.Language, class, platform string) string {
	maker := machineWord(w, class)
	switch platform {
	case "rtx_spark", "dgx_spark":
		return "NVIDIA " + machineWord(w, platform)
	case "discrete":
		return w.T("%s, a discrete graphics card", cmp.Or(maker, "NVIDIA"))
	}
	return maker
}

// machineCharge returns the tone for a battery charge level.
func machineCharge(category string) core.Tone {
	switch category {
	case "good":
		return core.ToneGood
	case "warn":
		return core.ToneWarn
	case "bad", "critical":
		return core.ToneError
	}
	return core.ToneInfo
}

// machineBar draws a progress bar of width cells colored by tone for a 0..1 ratio where higher is better.
func machineBar(th m.Theme, share float64, width int, tone core.Tone) m.Node {
	share = max(0, min(1, share))
	filled := int(share*float64(width) + 0.5)
	if share > 0 && filled == 0 {
		filled = 1
	}
	return m.RichText(m.Props{Style: m.NewStyle().H(1).W(width).Fixed().NoWrapText()},
		m.S(strings.Repeat("━", filled), m.NewStyle().FGColor(kit.Tone(th, tone))),
		m.S(strings.Repeat("━", width-filled), m.NewStyle().FGColor(kit.Faint(th))),
	)
}

// machinePage displays the host hardware, operating system, and battery state, refreshing the battery every 30 seconds.
var machinePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clipboard := m.UseClipboard(c)
	facts := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*machinev1.FactsResponse, error) {
		return machinev1connect.NewMachineServiceClient(conn).Facts(ctx, &machinev1.FactsRequest{})
	}, nil)
	battery := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.BatteryResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Battery(ctx, &agentv1.BatteryRequest{})
	}, nil)
	m.UseInterval(c, 30*time.Second, battery.Reload)

	answer := facts.Value
	machine := answer.GetMachine()
	memory := ""
	if gb := machine.GetRamGb(); gb > 0 {
		memory = w.Size(float64(gb) * (1 << 30))
	}
	var inside []string
	if machine.GetWsl() {
		inside = append(inside, w.T("Windows Subsystem for Linux"))
	}
	if machine.GetContainer() {
		inside = append(inside, w.T("a container"))
	}
	system := strings.TrimSpace(machineWord(w, machine.GetOsFamily()) + " " + machine.GetOsRelease())
	// The heading shows the system, so the sheet leaves it out.
	sheet := []kit.Fact{
		{Name: w.T("Runs inside"), Value: w.Capital(w.List(inside...))},
		{Name: w.T("Architecture"), Value: machine.GetNativeArch(), Code: true},
		{Name: w.T("Processor"), Value: machine.GetCpuModel()},
		{Name: w.T("Processor maker"), Value: machine.GetVendor()},
		{Name: w.As("computer", "Memory"), Value: memory},
		{Name: w.T("Graphics"), Value: machineGraphics(w, machine.GetGpuClass(), answer.GetNvidiaPlatform())},
		{Name: w.T("Language"), Value: answer.GetLocale(), Code: true},
	}

	kind := machineKind(w, answer.GetMachineKind())
	power := battery.Value
	var charge m.Node
	powerSheet := []kit.Fact{}
	note := ""
	if power.GetAvailable() {
		tone := machineCharge(power.GetCategory())
		state := w.T("On battery")
		switch {
		case power.GetCharging():
			state = w.T("Plugged in and charging")
		case power.GetPlugged():
			state = w.T("Plugged in")
		}
		left := ""
		if seconds := power.GetSecondsLeft(); seconds > 0 && !power.GetPlugged() {
			left = kit.Took(time.Duration(seconds) * time.Second)
		}
		saver := ""
		if power.GetSaver() {
			saver = w.T("On")
		}
		percent := strconv.Itoa(int(power.GetPercent())) + "%"
		note = w.T("battery %s", percent)
		if power.GetCharging() {
			note = w.T("charging, %s", percent)
		}
		charge = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)}, machineBar(th, float64(power.GetPercent())/100, 24, tone),
			m.Text(percent, kit.Line().FGColor(kit.Tone(th, tone))))
		powerSheet = append(powerSheet,
			kit.Fact{Name: w.T("Charge"), Value: percent, Tone: tone},
			kit.Fact{Name: w.T("Power"), Value: state},
			kit.Fact{Name: w.T("Time left"), Value: left},
			kit.Fact{Name: w.T("Power saving"), Value: saver})
	}

	copyText := func() {
		var lines []string
		head := []kit.Fact{{Name: w.T("Machine"), Value: kind}, {Name: w.T("System"), Value: system}}
		for _, fact := range append(append(head, sheet...), powerSheet...) {
			if strings.TrimSpace(fact.Value) != "" {
				lines = append(lines, fact.Name+": "+fact.Value)
			}
		}
		clipboard.Copy(strings.Join(lines, "\n"))
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Machine"), Text: w.T("Copied to clipboard."), Key: "machine-copy"})
	}
	report := kit.Action{Key: "o", Title: w.T("status report"), Run: func() { nav.Open("system", "computer") }}
	page := kit.PageProps{
		Title: w.T("Machine"), Note: note, Close: open.Close, Busy: facts.Loading && facts.Ready,
		Actions: []kit.Action{
			{Key: "c", Title: w.T("copy"), Off: off(!facts.Ready, w.T("Machine details are still loading.")), Run: copyText},
			report,
			{Key: "R", Title: w.T("refresh"), Run: func() {
				facts.Reload()
				battery.Reload()
			}},
		},
	}
	if !facts.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: facts.Problem == "", Problem: facts.Problem,
			Action: &kit.Action{Title: w.T("Try again"), Run: facts.Reload}}))
	}
	// The machine's sheet and the battery's share one name column, so their values start in one place.
	wide := kit.FactsWidth(sheet, powerSheet)
	var batteryPart m.Node
	switch {
	case !battery.Ready && battery.Problem != "":
		batteryPart = kit.Part(th, w.T("Battery"), m.Text(battery.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	case !battery.Ready:
		batteryPart = kit.Part(th, w.T("Battery"), m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	case power.GetAvailable():
		batteryPart = kit.Part(th, w.T("Battery"), charge, kit.FactsWide(powerSheet, wide))
	default:
		batteryPart = kit.Part(th, w.T("Battery"), kit.Quiet(th, w.T("No battery detected on this host, or its state cannot be read.")))
	}
	return kit.Page(page, kit.Scroll("machine",
		kit.Heading(th, kind, system),
		kit.FactsWide(sheet, wide),
		batteryPart,
		kit.Quiet(th, w.T("These details describe the host running icebath, shared across all profiles. Open the status report for more details, including disks.")),
		kit.Buttons("machine", report),
	))
})
