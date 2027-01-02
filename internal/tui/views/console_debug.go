package views

import (
	"context"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	debugv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/debug/v1"
	diagnosticsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/diagnostics/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type sharedLinksPanelProps struct {
	Runtime   *rt.Runtime
	Links     []*debugv1.Link // links from the latest upload
	OnDeleted func(address string)
	OnNotice  func(string)
}

// sharedLinksPanel lists shared debug reports that are still online and deletes them.
var sharedLinksPanel = component.New(func(c *state.Ctx, p sharedLinksPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	reloads, setReloads := state.UseState(c, 0)
	pending, setPending := state.UseState(c, []*debugv1.Link(nil))
	confirm, setConfirm := state.UseState[*debugv1.Link](c, nil)
	confirmAll, setConfirmAll := state.UseState(c, false)

	latest := ""
	if len(p.Links) > 0 {
		latest = p.Links[0].GetAddress()
	}
	state.UseEffect(c, func() state.Cleanup {
		setPending(nil)
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Debug == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Debug.Pending(bg, &debugv1.PendingRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setPending(resp.GetLinks())
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, latest, reloads))

	seen := map[string]bool{}
	var allLinks []*debugv1.Link
	var rows []element.Node
	for _, lk := range append(append([]*debugv1.Link(nil), p.Links...), pending...) {
		link := lk
		addr := link.GetAddress()
		if seen[addr] {
			continue
		}
		seen[addr] = true
		allLinks = append(allLinks, link)
		desc := link.GetService()
		if link.GetUntil() != nil {
			if link.GetDeletes() {
				desc += " · auto-deleted " + link.GetUntil().AsTime().Local().Format("Jan 2 15:04")
			} else {
				desc += " · expires " + link.GetUntil().AsTime().Local().Format("Jan 2 15:04")
			}
		} else if link.GetDeletes() {
			desc += " · deleted by icebath"
		}
		rows = append(rows, kit.ListRow(t, link.GetTitle(), addr, desc,
			kit.SecondaryBtn(fmt.Sprintf("debug-link-copy-%d", len(rows)), "Copy", style.ToneAuto, func() {
				conCopyNotice(curApp, addr, "Copied link", p.OnNotice)
			}),
			kit.SecondaryBtn(fmt.Sprintf("debug-link-delete-%d", len(rows)), "Delete", style.Danger, func() { setConfirm(link) }),
		))
	}
	var headAct element.Node
	if len(allLinks) > 1 {
		headAct = kit.SecondaryBtn("debug-link-delete-all", "Delete all", style.Danger, func() { setConfirmAll(true) })
	}
	var nodes []element.Node
	if card := kit.GroupCard(t, "Shared links", kit.Plural(len(rows), "link", "links"), headAct, rows...); card != nil {
		nodes = append(nodes, card)
	}
	deleteAddrs := func(addrs []string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Debug == nil || len(addrs) == 0 {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.Debug.Delete(bg, &debugv1.DeleteRequest{Addresses: addrs, RequestId: rand.Text()})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			var msgs []string
			for _, d := range resp.GetDeleted() {
				if d.GetDone() && p.OnDeleted != nil {
					p.OnDeleted(d.GetAddress())
				}
				if d.GetSaid() != "" {
					msgs = append(msgs, d.GetSaid())
				}
			}
			if p.OnNotice != nil && len(msgs) > 0 {
				p.OnNotice(strings.Join(msgs, " "))
			}
			setReloads(reloads + 1)
		}()
	}
	if confirm != nil {
		addr := confirm.GetAddress()
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "debug-link-confirm",
			Title:        "Delete shared link?",
			Message:      "This removes " + addr + " from " + confirm.GetService() + ".",
			ConfirmLabel: "Delete",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm(nil) },
			OnConfirm: func() {
				setConfirm(nil)
				deleteAddrs([]string{addr})
			},
		}))
	}
	if confirmAll && len(allLinks) > 0 {
		var addrs []string
		for _, lk := range allLinks {
			addrs = append(addrs, lk.GetAddress())
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "debug-link-all-confirm",
			Title:        fmt.Sprintf("Delete all %s?", kit.Plural(len(addrs), "shared link", "shared links")),
			Message:      "Removes all listed debug links from their hosting paste services.",
			ConfirmLabel: "Delete all",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmAll(false) },
			OnConfirm: func() {
				setConfirmAll(false)
				deleteAddrs(addrs)
			},
		}))
	}
	if len(nodes) == 0 {
		return nil
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

type profilingPanelProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
}

// profilingPanel records CPU profiles and memory dumps of the server process.
var profilingPanel = component.New(func(c *state.Ctx, p profilingPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	reloads, setReloads := state.UseState(c, 0)
	dumps, setDumps := state.UseState[*diagnosticsv1.DumpsResponse](c, nil)
	errText, setErrText := state.UseState(c, "")
	dumping, setDumping := state.UseState(c, false)
	recording, setRecording := state.UseState(c, false)
	length, setLength := state.UseState(c, "30")
	customSecs, setCustomSecs := state.UseState(c, "")
	profile, setProfile := state.UseState[*diagnosticsv1.CpuProfileResponse](c, nil)

	svcs := p.Runtime.Services()
	notice := func(msg string) {
		if p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Diagnostics == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Diagnostics.Dumps(bg, &diagnosticsv1.DumpsRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setDumps(resp)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, reloads))

	record := func() {
		if recording || svcs == nil || svcs.Diagnostics == nil {
			return
		}
		secs := 30
		if raw := strings.TrimSpace(customSecs); raw != "" {
			v, err := strconv.Atoi(raw)
			if err != nil || v < 1 || v > 600 {
				notice("Enter a duration between 1 and 600 seconds.")
				return
			}
			secs = v
		} else {
			switch length {
			case "10":
				secs = 10
			case "60":
				secs = 60
			}
		}
		dur := time.Duration(secs) * time.Second
		setRecording(true)
		go func() {
			defer setRecording(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), dur+30*time.Second)
			defer cancel()
			resp, err := svcs.Diagnostics.CpuProfile(bg, &diagnosticsv1.CpuProfileRequest{Duration: durationpb.New(dur), RequestId: rand.Text()})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			setProfile(resp)
			notice("CPU profile saved")
		}()
	}
	dump := func() {
		if dumping || svcs == nil || svcs.Diagnostics == nil {
			return
		}
		setDumping(true)
		go func() {
			defer setDumping(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
			defer cancel()
			resp, err := svcs.Diagnostics.HeapDump(bg, &diagnosticsv1.HeapDumpRequest{RequestId: rand.Text()})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			notice("Saved memory dump, " + kit.FormatBytes(resp.GetDump().GetSize()))
			setReloads(reloads + 1)
		}()
	}

	recordLbl := "Record"
	if recording {
		recordLbl = "Recording..."
	}
	cpuRows := []element.Node{
		kit.ListRow(t, "CPU profile", "", "Samples the CPU usage of the server (1–600s).",
			kit.SegmentedBar("diag-cpu", []kit.SegmentOption{
				{Label: "10s", Value: "10"},
				{Label: "30s", Value: "30"},
				{Label: "60s", Value: "60"},
			}, length, func(v string) {
				setLength(v)
				setCustomSecs("")
			}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "diag-cpu-custom", Width: style.Cells(9), Elevation: -1},
						Value: state.Bind(customSecs, setCustomSecs),
					},
					Placeholder: "sec",
					OnSubmit:    func(string) { record() },
				},
			}),
			kit.SecondaryBtn("diag-cpu-record", recordLbl, style.ToneAuto, record),
		),
	}
	if profile != nil {
		sum := fmt.Sprintf("%s CPU in %s", profile.GetSampled().AsDuration().Round(time.Millisecond), profile.GetRecorded().AsDuration().Round(time.Millisecond))
		if profile.GetContinuous() {
			sum += " · from the continuous profile"
		}
		lines := []element.Node{
			component.Text(sum, style.Style{FG: t.FG, Attrs: style.Bold}),
			component.Text(profile.GetPath(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		}
		if profile.GetText() != "" {
			lines = append(lines, component.Text(profile.GetText(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		cpuRows = append(cpuRows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...))
		funcs := profile.GetFunctions()
		if len(funcs) > 20 {
			funcs = funcs[:20]
		}
		if len(funcs) > 0 {
			table := []element.Node{cpuLine(t, "Function", "Self", "Total", t.FGSecondary)}
			for _, f := range funcs {
				label := f.GetName()
				if place := strings.TrimSpace(f.GetPlace()); place != "" {
					label += " (" + place + ")"
				}
				table = append(table, cpuLine(t, label, f.GetFlat().AsDuration().Round(time.Millisecond).String(),
					f.GetCumulative().AsDuration().Round(time.Millisecond).String(), t.FG))
			}
			cpuRows = append(cpuRows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, table...))
		}
	}

	dumpLbl := "Dump memory"
	if dumping {
		dumpLbl = "Saving..."
	}
	dumpRows := []element.Node{
		kit.ListRow(t, "Memory dump", "", "Saves a heap profile of the server process.",
			kit.SecondaryBtn("diag-heap-dump", dumpLbl, style.ToneAuto, dump),
		),
	}
	if errText != "" {
		dumpRows = append(dumpRows, kit.StatusRow(t.Danger, t.Danger, errText))
	}
	for _, d := range dumps.GetDumps() {
		trigger := "manual"
		switch d.GetTrigger() {
		case diagnosticsv1.Trigger_TRIGGER_HIGH:
			trigger = "high memory"
		case diagnosticsv1.Trigger_TRIGGER_LAST:
			trigger = "memory limit"
		}
		file := d.GetProfile()
		if file == "" {
			file = d.GetFacts()
		}
		dumpRows = append(dumpRows, kit.ListRow(t, d.GetAt().AsTime().Local().Format("Jan 2 15:04:05"),
			fmt.Sprintf("%s · %s · pid %d", trigger, kit.FormatBytes(d.GetSize()), d.GetPid()), filepath.Base(file)))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		kit.GroupCard(t, "", "", nil, cpuRows...),
		kit.GroupCard(t, "Memory dumps", dumps.GetFolder(), nil, dumpRows...),
	)
})

func cpuLine(t style.Theme, name, self, total string, fg style.Color) element.Node {
	return component.Row(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		component.Text(name, style.Style{FG: fg, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate}),
		component.Text(fmt.Sprintf("%9s", self), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		component.Text(fmt.Sprintf("%9s", total), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
	)
}

type eventBuffersCardProps struct {
	Runtime *rt.Runtime
}

// eventBuffersCard shows how full the server's event replay buffers are.
var eventBuffersCard = component.New(func(c *state.Ctx, p eventBuffersCardProps) element.Node {
	t := state.Use(c, app.Theme)
	stats, setStats := state.UseState[*agentv1.EventStatsResponse](c, nil)
	errText, setErrText := state.UseState(c, "")
	reloads, setReloads := state.UseState(c, 0)

	svcs := p.Runtime.Services()
	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Agent == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Agent.EventStats(bg, &agentv1.EventStatsRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setStats(resp)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, reloads))

	refreshBtn := kit.SecondaryBtn("debug-events-refresh", "Refresh", style.ToneAuto, func() { setReloads(reloads + 1) })
	if errText != "" && stats == nil {
		return kit.GroupCard(t, "", "", nil,
			kit.ListRow(t, "Event replay buffers", "", errText, refreshBtn),
		)
	}
	if stats == nil {
		return nil
	}
	meta := fmt.Sprintf("%s · %s", kit.Plural(int(stats.GetSessions()), "session", "sessions"), kit.Plural(int(stats.GetEvents()), "event", "events"))
	desc := kit.FormatBytes(stats.GetBytes())
	if limit := stats.GetMaxBytesProcess(); limit > 0 {
		desc += " of " + kit.FormatBytes(limit)
	}
	if per := stats.GetMaxPerSession(); per > 0 {
		desc += fmt.Sprintf(" · up to %s per session", kit.Plural(int(per), "event", "events"))
	}
	return kit.GroupCard(t, "", "", nil, kit.ListRow(t, "Event replay buffers", meta, desc, refreshBtn))
})
