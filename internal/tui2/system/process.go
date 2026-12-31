package system

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	diagnosticsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/diagnostics/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/diagnostics/v1/diagnosticsv1connect"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1/statusv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// readEvery is how often the page reads the server's health again, which no stream sends.
const readEvery = 5 * time.Second

// process shows how the server process does: its memory, its disk and its chat apps, with the profiles that say where they went.
var process = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	seconds, setSeconds := state.UseState(c, 30.0)
	live := link.Load(c, func(ctx context.Context, conn link.Conn) (*statusv1.HealthResponse, error) {
		return statusv1connect.NewStatusServiceClient(conn).Health(ctx, &statusv1.HealthRequest{})
	})
	state.UseInterval(c, readEvery, live.Reload)
	dumps := link.Load(c, func(ctx context.Context, conn link.Conn) (*diagnosticsv1.DumpsResponse, error) {
		return diagnosticsv1connect.NewDiagnosticsServiceClient(conn).Dumps(ctx, &diagnosticsv1.DumpsRequest{})
	})
	dump := link.Do(c, link.Act[struct{}]{Name: "Write a memory profile", Inline: true, Done: func(struct{}, link.Outcome) { dumps.Reload() },
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := diagnosticsv1connect.NewDiagnosticsServiceClient(conn).HeapDump(ctx, &diagnosticsv1.HeapDumpRequest{})
			return link.Outcome{Said: "The server wrote a memory profile.", Detail: cmp.Or(done.GetDump().GetProfile(), done.GetDump().GetFacts())}, err
		}})
	record := link.Task(c, link.Job[time.Duration, *diagnosticsv1.CpuProfileResponse]{Name: "Record CPU use", Inline: true, Run: recordCPU})
	ui.UseCommands(c, ui.Do("Write a memory profile", "m", dump, struct{}{}), ui.Do("Record CPU use", "u", record, time.Duration(seconds)*time.Second))

	var recording element.Node
	if record.Pending() {
		recording = component.Spinner(component.SpinnerProps{Label: fmt.Sprintf("Recording for %.0f seconds", seconds)})
	}
	return component.ScrollView(component.ScrollViewProps{Label: "Server process", Style: ui.Fill},
		component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
			ui.Show(live, func(h *statusv1.HealthResponse) element.Node { return ui.Sheet(healthFacts(words, h)...) }),
			ui.Heading("Memory profiles"),
			ui.Show(dumps, func(d *diagnosticsv1.DumpsResponse) element.Node { return dumpList(words, d) }),
			ui.Buttons(false, ui.Do("Write a memory profile", "m", dump, struct{}{})), ui.Outcome(dump),
			ui.Heading("CPU use"),
			component.Row(component.Props{Gap: 2, AlignItems: style.End},
				component.NumberInput(component.NumberInputProps{Number: component.Number{Field: component.Field[float64]{Props: component.Props{Label: "Seconds", Style: style.Style{Width: 12}},
					Value: state.Bind(seconds, setSeconds)}, Min: 1, Max: 600, Step: 10}}),
				ui.Button(ui.Do("Record CPU use", "u", record, time.Duration(seconds)*time.Second), false)),
			recording, ui.Outcome(record), busiest(words, record.State())))
})

// healthFacts puts the server's health into lines, leaving out what this system does not report.
func healthFacts(words *lang.Language, h *statusv1.HealthResponse) []ui.Fact {
	const mb = 1 << 20
	pressure := func(level string) (ui.State, string) {
		switch level {
		case "ok":
			return ui.Good, "Enough"
		case "elevated":
			return ui.Attention, "Getting short"
		case "critical":
			return ui.Failed, "Nearly out"
		}
		return ui.Plain, "This system does not say"
	}
	all := []ui.Fact{{Label: "Server", Value: h.GetState(), State: map[string]ui.State{"running": ui.Good, "starting": ui.Working, "draining": ui.Attention}[h.GetState()]},
		{Label: "Version", Value: cmp.Or(strings.TrimPrefix(h.GetVersion(), "dev"), "Development build")}}
	if h.GetExitReason() != "" {
		all = append(all, ui.Fact{Label: "Last stop", Value: strings.ReplaceAll(h.GetExitReason(), "_", " ")})
	}
	m := h.GetMemory()
	at, word := pressure(m.GetPressure())
	memory := ui.Fact{Label: "Memory", Value: word, State: at}
	size := func(label string, value *int64) {
		if value != nil {
			memory.Rows = append(memory.Rows, ui.Fact{Label: label, Value: words.Size(float64(*value * mb))})
		}
	}
	size("Used by the server", m.ResidentMb)
	size("Free on the computer", m.SystemAvailableMb)
	size("On the computer", m.SystemTotalMb)
	size("Moved to disk", m.SwapUsedMb)
	if m.GetLastBootUnclean() {
		why := []string{}
		for _, reason := range []struct {
			set  bool
			said string
		}{{m.GetLastBootSuspectedOom() || m.GetLastBootOomKill() != "", "The system probably stopped it for its memory use."},
			{m.GetLastBootWatchdogExit(), "It stopped itself near its memory limit."}, {m.GetLastBootMemoryStarved(), "The computer was short of memory."}} {
			if reason.set {
				why = append(why, reason.said)
			}
		}
		memory.Rows = append(memory.Rows, ui.Fact{Label: "The server before this one", Value: "Did not stop cleanly", State: ui.Attention, Notes: why})
	}
	all = append(all, memory)
	d := h.GetDisk()
	at, word = pressure(d.GetPressure())
	disk := ui.Fact{Label: "Disk with the settings folder", Value: word, State: at}
	if d.FreeMb != nil && d.TotalMb != nil {
		disk.Rows = append(disk.Rows, ui.Fact{Label: "Free", Value: words.Size(float64(d.GetFreeMb()*mb)) + " of " + words.Size(float64(d.GetTotalMb()*mb))})
	}
	all = append(all, disk)
	for _, p := range h.GetPlatforms() {
		f := ui.Fact{Label: p.GetKey(), Value: p.GetState(), State: map[string]ui.State{"connected": ui.Good, "connecting": ui.Working, "retrying": ui.Attention, "fatal": ui.Failed, "paused": ui.Off, "disabled": ui.Off}[p.GetState()]}
		if p.GetErrorMessage() != "" {
			f.Notes = append(f.Notes, p.GetErrorMessage())
		}
		if p.GetNeedsAttention() {
			f.State, f.Notes = ui.Attention, append(f.Notes, "It waits for you to act.")
		}
		all = append(all, f)
	}
	if r := h.GetReport(); r.GetEnabled() || r.GetNote() != "" {
		f := ui.Fact{Label: "Status reports to the host", Value: cmp.Or(r.GetOutcome(), "None sent yet"), State: ui.Plain}
		if r.GetNote() != "" {
			f.Notes = []string{r.GetNote()}
		}
		if r.GetLastAt() != nil {
			f.Rows = append(f.Rows, ui.Fact{Label: "Last sent", Value: words.Ago(time.Since(r.GetLastAt().AsTime()))})
		}
		all = append(all, f)
	}
	return all
}

// dumpList shows the profiles the server kept, with why it wrote each.
func dumpList(words *lang.Language, d *diagnosticsv1.DumpsResponse) element.Node {
	if len(d.GetDumps()) == 0 {
		return ui.Quiet("None yet. The server writes one by itself when its memory use gets high, and keeps them in "+d.GetFolder()+".", ui.Prose)
	}
	why := map[diagnosticsv1.Trigger]string{diagnosticsv1.Trigger_TRIGGER_MANUAL: "asked for", diagnosticsv1.Trigger_TRIGGER_HIGH: "memory use was high",
		diagnosticsv1.Trigger_TRIGGER_LAST: "just before the server stopped itself"}
	facts := make([]ui.Fact, len(d.GetDumps()))
	for i, dump := range d.GetDumps() {
		facts[i] = ui.Fact{Label: words.Ago(time.Since(dump.GetAt().AsTime())), Value: words.Size(float64(dump.GetSize())) + ", " + why[dump.GetTrigger()],
			Notes: []string{cmp.Or(dump.GetProfile(), dump.GetFacts())}}
	}
	return ui.Sheet(facts...)
}

// busiest shows the functions that used the most CPU time in the last recording.
func busiest(words *lang.Language, p *diagnosticsv1.CpuProfileResponse) element.Node {
	if p == nil {
		return ui.Quiet("Records what the server spends CPU time on and writes a profile that go tool pprof reads.", ui.Prose)
	}
	const most = 15
	facts := []ui.Fact{{Label: "Profile", Value: p.GetPath()}, {Label: "Used", Value: words.Span(p.GetSampled().AsDuration()) + " of CPU time in " + words.Span(p.GetRecorded().AsDuration())}}
	if p.GetContinuous() {
		facts[1].Notes = []string{"From the profile the server records all the time."}
	}
	for _, f := range p.GetFunctions()[:min(len(p.GetFunctions()), most)] {
		facts = append(facts, ui.Fact{Label: words.Span(f.GetCumulative().AsDuration()), Value: f.GetName(), Notes: []string{f.GetPlace()}})
	}
	return ui.Sheet(facts...)
}

// recordCPU records the server's CPU use for a while and hands over what it was spent on.
func recordCPU(ctx context.Context, w *icebath.Client, long time.Duration, tell func(*diagnosticsv1.CpuProfileResponse)) (link.Outcome, error) {
	done, err := diagnosticsv1connect.NewDiagnosticsServiceClient(link.ConnOf(ctx, w)).CpuProfile(ctx, &diagnosticsv1.CpuProfileRequest{Duration: durationpb.New(long)})
	if err == nil {
		tell(done)
	}
	return link.Outcome{}, err
}
