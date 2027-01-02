package views

import (
	"context"
	"fmt"
	"strings"
	"time"

	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

func conCopyNotice(curApp *app.App, text, okMsg string, onNotice func(string)) {
	if onNotice == nil {
		return
	}
	if curApp == nil {
		onNotice("Clipboard unavailable")
		return
	}
	if err := curApp.Clipboard().Write(text); err != nil {
		onNotice("Copied in-app (terminal has no clipboard access)")
		return
	}
	onNotice(okMsg)
}

// healthRows converts StatusService.Health into the same rows System status renders.
func healthRows(h *statusv1.HealthResponse) []*statusv1.Row {
	pressureMark := func(p string) statusv1.Mark {
		switch p {
		case "ok":
			return statusv1.Mark_MARK_GOOD
		case "elevated":
			return statusv1.Mark_MARK_WARN
		case "critical":
			return statusv1.Mark_MARK_BAD
		default:
			return statusv1.Mark_MARK_OFF
		}
	}
	mb := func(n int64) string { return kit.FormatBytes(n << 20) }

	server := &statusv1.Row{Label: "Server", Value: h.GetState(), Mark: statusv1.Mark_MARK_GOOD}
	if h.GetState() != "running" {
		server.Mark = statusv1.Mark_MARK_WARN
	}
	if h.GetVersion() != "" {
		server.Value += " · " + h.GetVersion()
	}
	if h.GetExitReason() != "" {
		server.Notes = append(server.Notes, "Last exit: "+strings.ReplaceAll(h.GetExitReason(), "_", " "))
	}
	rows := []*statusv1.Row{server}

	if m := h.GetMemory(); m != nil {
		var parts []string
		if m.ResidentMb != nil {
			parts = append(parts, mb(m.GetResidentMb())+" used by icebath")
		}
		if m.SystemAvailableMb != nil && m.SystemTotalMb != nil {
			parts = append(parts, fmt.Sprintf("%s free of %s", mb(m.GetSystemAvailableMb()), mb(m.GetSystemTotalMb())))
		}
		if m.GetSwapUsedMb() > 0 {
			parts = append(parts, mb(m.GetSwapUsedMb())+" swap")
		}
		if len(parts) == 0 {
			parts = append(parts, m.GetPressure())
		}
		row := &statusv1.Row{Label: "Memory", Value: strings.Join(parts, " · "), Mark: pressureMark(m.GetPressure())}
		switch {
		case m.GetLastBootOomKill() != "":
			row.Notes = append(row.Notes, "Last run was killed for low memory ("+m.GetLastBootOomKill()+")")
		case m.GetLastBootSuspectedOom(), m.GetLastBootMemoryStarved():
			row.Notes = append(row.Notes, "Last run may have run out of memory")
		case m.GetLastBootWatchdogExit():
			row.Notes = append(row.Notes, "Last run was stopped by the watchdog")
		case m.GetLastBootUnclean():
			row.Notes = append(row.Notes, "Last run did not shut down cleanly")
		}
		rows = append(rows, row)
		if ms, is := m.GetMemoryStall(), m.GetIoStall(); ms != nil || is != nil {
			var parts []string
			if ms != nil {
				s := fmt.Sprintf("memory %.1f%% (10s %.1f%%)", ms.GetSomeAvg60(), ms.GetSomeAvg10())
				if ms.GetFullAvg60() > 0 || ms.GetFullAvg10() > 0 {
					s += fmt.Sprintf(" · full %.1f%% (10s %.1f%%)", ms.GetFullAvg60(), ms.GetFullAvg10())
				}
				parts = append(parts, s)
			}
			if is != nil {
				s := fmt.Sprintf("disk %.1f%% (10s %.1f%%)", is.GetSomeAvg60(), is.GetSomeAvg10())
				if is.GetFullAvg60() > 0 || is.GetFullAvg10() > 0 {
					s += fmt.Sprintf(" · full %.1f%% (10s %.1f%%)", is.GetFullAvg60(), is.GetFullAvg10())
				}
				parts = append(parts, s)
			}
			rows = append(rows, &statusv1.Row{
				Label: "Stall (60s avg)",
				Value: strings.Join(parts, " · "),
				Mark:  statusv1.Mark_MARK_OFF,
			})
		}
	}
	if d := h.GetDisk(); d != nil {
		val := d.GetPressure()
		if d.FreeMb != nil && d.TotalMb != nil {
			val = fmt.Sprintf("%s free of %s", mb(d.GetFreeMb()), mb(d.GetTotalMb()))
		}
		if d.UsedPercent != nil {
			val += fmt.Sprintf(" · %.0f%% used", d.GetUsedPercent())
		}
		rows = append(rows, &statusv1.Row{Label: "Disk", Value: val, Mark: pressureMark(d.GetPressure())})
	}
	for _, pl := range h.GetPlatforms() {
		row := &statusv1.Row{Label: pl.GetKey(), Value: pl.GetState(), Mark: statusv1.Mark_MARK_OFF}
		switch pl.GetState() {
		case "connected":
			row.Mark = statusv1.Mark_MARK_GOOD
		case "connecting", "retrying":
			row.Mark = statusv1.Mark_MARK_WARN
		case "fatal":
			row.Mark = statusv1.Mark_MARK_BAD
		}
		if pl.GetNeedsAttention() {
			row.Mark = statusv1.Mark_MARK_WARN
			row.Value += " · needs attention"
		}
		if pl.GetErrorCode() != "" {
			row.Value += " · " + pl.GetErrorCode()
		}
		if pl.GetRetryingSince() != nil {
			row.Value += " · retrying since " + pl.GetRetryingSince().AsTime().Local().Format("15:04:05")
		}
		if pl.GetErrorMessage() != "" {
			row.Notes = append(row.Notes, pl.GetErrorMessage())
		}
		rows = append(rows, row)
	}
	if r := h.GetReport(); r.GetEnabled() {
		row := &statusv1.Row{Label: "Status reports", Value: "on", Mark: statusv1.Mark_MARK_GOOD}
		var bits []string
		if r.GetOutcome() != "" {
			out := "last " + r.GetOutcome()
			if r.GetStatusCode() > 0 {
				out += fmt.Sprintf(" (HTTP %d)", r.GetStatusCode())
			}
			if r.GetLastAt() != nil {
				out += " at " + r.GetLastAt().AsTime().Local().Format("15:04:05")
			}
			bits = append(bits, out)
			if r.GetOutcome() != "stored" {
				row.Mark = statusv1.Mark_MARK_WARN
			}
		} else {
			bits = append(bits, "on")
		}
		if r.GetSender() {
			bits = append(bits, "sender")
		}
		if r.GetSeq() > 0 {
			bits = append(bits, fmt.Sprintf("seq %d", r.GetSeq()))
		}
		if r.GetInterval() != nil && r.GetInterval().AsDuration() > 0 {
			bits = append(bits, "every "+kit.FormatDurationShort(r.GetInterval().AsDuration()))
		}
		if r.GetNextAt() != nil {
			bits = append(bits, "next "+r.GetNextAt().AsTime().Local().Format("15:04:05"))
		}
		row.Value = strings.Join(bits, " · ")
		if r.GetNote() != "" {
			row.Notes = append(row.Notes, r.GetNote())
		}
		rows = append(rows, row)
	}
	return rows
}

type statusTextDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnNotice func(string)
}

// statusTextDialog shows StatusService.Dump as plain text for bug reports.
var statusTextDialog = component.New(func(c *state.Ctx, p statusTextDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	keys, setKeys := state.UseState(c, false)
	body, setBody := state.UseState(c, "")
	errText, setErrText := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Status == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Status.Dump(bg, &statusv1.DumpRequest{Keys: keys})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setBody(resp.GetText())
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, keys))

	nodes := []element.Node{
		kit.SettingRow(t, "Show key ends", "", "First and last four characters of each key.",
			component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "status-text-keys"},
					Value: state.Bind(keys, setKeys),
				},
			}), false),
		kit.Hairline(t, 1),
	}
	if errText != "" {
		nodes = append(nodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	} else if body == "" {
		nodes = append(nodes, kit.LoadingRow(t, "Loading status report..."))
	} else {
		nodes = append(nodes, component.Text(strings.TrimSpace(body), style.Style{FG: t.FG, TextWrap: style.WrapWord}))
	}

	var acts []element.Node
	if body != "" {
		acts = append(acts,
			kit.SecondaryBtn("status-text-close", "Close", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("status-text-copy", "Copy", style.Primary, func() {
				conCopyNotice(curApp, body, "Copied status report", p.OnNotice)
			}),
		)
	} else {
		acts = append(acts, kit.PrimaryBtn("status-text-close", "Close", style.Primary, p.OnClose))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "status-text-dialog",
		Title:    "Status report",
		Subtitle: "Plain text for bug reports",
		MaxWidth: 96,
		OnClose:  p.OnClose,
		Actions:  acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, nodes...))
})
