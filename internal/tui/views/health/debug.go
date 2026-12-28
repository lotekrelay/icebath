package health

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	icebath "github.com/lotekrelay/icebath-server/v2"
	debugv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/debug/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/debug/v1/debugv1connect"
	diagnosticsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/diagnostics/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/diagnostics/v1/diagnosticsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// debugStart is the diagnostic report's parsed argument, which uses the same words as the /debug command.
type debugStart struct {
	profile string
	tab     string
	remove  []string // Shared report addresses to delete. The view asks for confirmation when it opens.
	want    collectWant
}

// collectWant selects the report to collect.
type collectWant struct {
	full  bool  // Collects the masked report with the logs instead of the public summary
	alone bool  // Leaves the full logs out of the full report
	lines int32 // Number of lines from the end of each log. Zero means the number in the settings.
}

// parseDebug parses the diagnostic report's argument: [@profile] [full] [lines], local [lines], share, pending, delete with
// addresses, or memory.
func parseDebug(arg string) debugStart {
	profile, rest := splitProfile(arg)
	start := debugStart{profile: profile, tab: "report"}
	words := strings.Fields(rest)
	if len(words) == 0 {
		return start
	}
	switch strings.ToLower(words[0]) {
	case "pending", "pastes":
		start.tab = "shared"
		return start
	case "delete":
		start.tab, start.remove = "shared", words[1:]
		return start
	case "memory", "heapdump", "cpuprofile":
		start.tab = "process"
		return start
	case "local":
		// The full report to read here, without the full logs that a shared report includes.
		start.want.full, start.want.alone = true, true
	}
	for _, word := range words {
		if strings.EqualFold(word, "full") {
			start.want.full = true
		} else if n, err := strconv.ParseInt(word, 10, 32); err == nil && n > 0 {
			start.want.lines = int32(n)
		}
	}
	return start
}

// debugView is the diagnostic report view.
var debugView = component.New(func(c *state.Ctx, arg string) element.Node {
	start := state.UseMemo(c, func() debugStart { return parseDebug(arg) }, state.On(arg))
	tab, setTab := state.UseState(c, start.tab)
	return kit.Body(kit.BodyProps{},
		aboutProfile(start.profile),
		tabs(state.Bind(tab, setTab),
			kit.Tab{ID: "report", Label: kit.T("Report"), Content: collectTab(start)},
			kit.Tab{ID: "shared", Label: kit.T("Shared reports"), Content: sharedTab(start)},
			kit.Tab{ID: "process", Label: kit.T("Memory and CPU"), Content: processTab()},
		),
	)
})

// collectTab collects a report, shows all its parts, and shares it after the user agrees to the destination.
var collectTab = component.New(func(c *state.Ctx, start debugStart) element.Node {
	env := kit.Use(c)
	client := debugv1connect.NewDebugServiceClient(env.Conn())
	want, setWant := state.UseState(c, start.want)
	part, setPart := state.UseState(c, "0")
	report := kit.UseQuery(c, func(ctx context.Context) (*debugv1.CollectResponse, error) {
		return client.Collect(ctx, &debugv1.CollectRequest{
			Profile: start.profile, Lines: want.lines, Alone: want.alone, Full: want.full, RequestId: uuid.NewString(),
		})
	}, want)
	r := report.Value
	parts := r.GetParts()
	at, _ := strconv.Atoi(part)
	if at >= len(parts) {
		at = 0
	}
	ready := len(parts) > 0 && !report.Pending

	kind := kit.Action{Label: kit.T("Full report with logs"), Key: "f", Do: func() {
		env.Ask(kit.T("Full report with logs"), kit.FormProps{
			Message: &debugv1.CollectRequest{Full: true, Lines: want.lines, Alone: want.alone},
			Only:    []string{"lines", "alone"}, Yes: kit.T("Collect"),
			Labels: map[string]string{"lines": kit.T("Last lines of each log"), "alone": kit.T("Leave out the full logs")},
			Hints: map[string]string{
				"lines": kit.T("At most 5000. Leave it empty to use the number from your settings."),
				"alone": kit.T("The report then includes only the last lines of each log."),
			},
			OnSubmit: func(_ context.Context, m proto.Message) error {
				asked := m.(*debugv1.CollectRequest)
				setPart("0")
				setWant(collectWant{full: true, alone: asked.GetAlone(), lines: asked.GetLines()})
				return nil
			},
		})
	}}
	if want.full {
		kind = kit.Action{Label: kit.T("Public summary"), Key: "f", Do: func() {
			setPart("0")
			setWant(collectWant{lines: want.lines})
		}}
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Share"), Key: "s", Primary: true, Disabled: !ready, Confirm: kit.Or(r.GetNotice(), kit.T("Upload this report?")),
			Do: func() { share(env, client, start.profile, r) }},
		kind,
		{Label: kit.T("Copy this part"), Key: "c", Disabled: !ready, Do: func() { env.Copy(parts[at].GetText()) }},
		{Label: kit.T("Save to a file"), Key: "w", Disabled: !ready, Do: func() {
			saveText(env, kit.T("Save the diagnostic report"), stamped("debug", ".txt"), reportText(parts))
		}},
		{Label: kit.T("Collect again"), Key: "r", Disabled: report.Pending, Do: report.Reload},
	}}, kit.Load(report, func(r *debugv1.CollectResponse) element.Node {
		said := kit.T("This is the public summary: versions, names that ship with icebath, setting names and error counts. Nothing has been uploaded.")
		if r.GetFull() {
			said = kit.T("This is the full report, with keys, tokens and passwords masked. Nothing has been uploaded.")
		}
		if len(parts) == 0 {
			return kit.Empty(kit.T("The report is empty."))
		}
		text := reader(parts[at].GetTitle(), parts[at].GetText())
		if len(parts) == 1 {
			return column(kit.Quiet(said), lead(text))
		}
		return column(kit.Quiet(said), kit.Split("debug-parts", 0.3,
			lead(component.List(component.ListProps[*debugv1.Part]{
				Collection: component.Collection[*debugv1.Part]{
					Props: component.Props{Label: kit.T("Parts"), Style: kit.Fill}, Items: parts,
					ItemText: func(p *debugv1.Part) string { return p.GetTitle() },
					Selected: state.Bind(strconv.Itoa(at), setPart),
				},
				Render: func(e component.Entry[*debugv1.Part]) element.Node {
					return component.Row(component.Props{Gap: 1}, component.Text(e.Item.GetTitle()),
						kit.Quiet(kit.Size(float64(len(e.Item.GetText())))))
				},
			})),
			// Each part has its own key, so that its text starts at the top.
			component.Col(component.Props{Key: strconv.Itoa(at), Style: kit.Fill}, text),
		))
	}))
})

// reportText joins a report's parts into one text.
func reportText(parts []*debugv1.Part) string {
	var out strings.Builder
	for i, p := range parts {
		if i > 0 {
			out.WriteString("\n\n===== " + p.GetTitle() + " =====\n\n")
		}
		out.WriteString(p.GetText())
	}
	return out.String()
}

// share uploads a collected report and shows its addresses.
func share(env *kit.Env, client debugv1connect.DebugServiceClient, profile string, r *debugv1.CollectResponse) {
	env.Task(kit.Task{Title: kit.T("Share the report"), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.N(len(r.GetParts()), "Uploading %d part", "Uploading %d parts", len(r.GetParts())), 0, 0)
		answer, err := client.Share(ctx, &debugv1.ShareRequest{Profile: profile, Token: r.GetToken(), RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		for _, link := range answer.GetLinks() {
			log.Say(style.Success, link.GetTitle()+": "+link.GetAddress())
		}
		for _, failure := range answer.GetFailures() {
			log.Say(style.Danger, failure)
		}
		env.Push(kit.T("Shared report"), sharedPage(sharedPageProps{profile: profile, answer: answer}))
		return nil
	}})
}

type sharedPageProps struct {
	profile string
	answer  *debugv1.ShareResponse
}

// sharedPage shows a newly shared report's addresses.
var sharedPage = component.New(func(c *state.Ctx, props sharedPageProps) element.Node {
	env := kit.Use(c)
	links, setLinks := state.UseState(c, props.answer.GetLinks())
	var failures []element.Node
	for _, failure := range props.answer.GetFailures() {
		failures = append(failures, kit.Banner(style.Warning, failure))
	}
	addresses := make([]string, len(links))
	for i, link := range links {
		addresses[i] = link.GetTitle() + ": " + link.GetAddress()
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Give these addresses to whoever is helping you."),
		Actions: []kit.Action{{Label: kit.T("Copy all addresses"), Key: "y", Primary: true, Disabled: len(links) == 0,
			Do: func() { env.Copy(strings.Join(addresses, "\n")) }}},
	}, append(failures, linkTable(env, props.profile, links, kit.T("All uploads were deleted."), func(gone []string) {
		setLinks(slices.DeleteFunc(slices.Clone(links), func(l *debugv1.Link) bool { return slices.Contains(gone, l.GetAddress()) }))
	}))...)
})

// linkTable lists uploads with their actions. After a deletion, it calls deleted with the deleted addresses.
func linkTable(env *kit.Env, profile string, links []*debugv1.Link, empty string, deleted func(gone []string)) element.Node {
	return lead(kit.Table(kit.TableProps[*debugv1.Link]{
		Label: kit.T("Shared reports"), Items: links, Empty: empty,
		Key: (*debugv1.Link).GetAddress, Selected: first(links, (*debugv1.Link).GetAddress),
		Columns: []kit.Column[*debugv1.Link]{
			{Title: kit.T("Part"), Width: 14, Text: func(l *debugv1.Link) string { return l.GetTitle() }},
			{Title: kit.T("Address"), Width: style.Fr(1), Text: func(l *debugv1.Link) string { return l.GetAddress() }},
			{Title: kit.T("Service"), Width: 16, Text: func(l *debugv1.Link) string { return l.GetService() }},
			{Title: kit.T("Online until"), Width: 28, Text: func(l *debugv1.Link) string {
				if l.GetUntil() == nil {
					return kit.T("You delete it")
				}
				return kit.When(at(l.GetUntil()))
			}},
		},
		OnOpen: func(l *debugv1.Link) { env.OpenLink(l.GetAddress()) },
		Actions: func(l *debugv1.Link) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Open in the browser"), Key: "o", Do: func() { env.OpenLink(l.GetAddress()) }},
				{Label: kit.T("Copy the address"), Key: "c", Do: func() { env.Copy(l.GetAddress()) }},
				{Label: kit.T("Delete"), Key: "d", Tone: style.Danger,
					Confirm: kit.T("Delete %s from %s? The address stops working for everyone.", l.GetAddress(), kit.Or(l.GetService(), kit.T("its service"))),
					Run: func(ctx context.Context) error {
						return deleteShared(ctx, env, profile, []string{l.GetAddress()}, deleted)
					}},
			}
		},
	}))
}

// deleteShared deletes uploads, shows the result for each, and calls deleted with the deleted addresses.
func deleteShared(ctx context.Context, env *kit.Env, profile string, addresses []string, deleted func(gone []string)) error {
	answer, err := debugv1connect.NewDebugServiceClient(env.Conn()).Delete(ctx, &debugv1.DeleteRequest{
		Profile: profile, Addresses: addresses, RequestId: uuid.NewString(),
	})
	if err != nil {
		return err
	}
	var gone []string
	rows := make([]element.Node, 0, len(addresses))
	for _, one := range answer.GetDeleted() {
		sign, tone := "✗ ", style.Danger
		if one.GetDone() {
			sign, tone = "✓ ", style.Success
			gone = append(gone, one.GetAddress())
		}
		rows = append(rows, kit.Toned(sign+one.GetAddress(), tone), component.Box(component.Props{Padding: style.Edges{Left: 2}},
			component.Text(one.GetSaid())))
	}
	env.Show(kit.T("Delete shared reports"), component.Col(component.Props{}, rows...))
	if len(gone) > 0 {
		deleted(gone)
	}
	return nil
}

// sharedTab lists the uploads that are still online.
var sharedTab = component.New(func(c *state.Ctx, start debugStart) element.Node {
	env := kit.Use(c)
	client := debugv1connect.NewDebugServiceClient(env.Conn())
	pending := kit.UseQuery(c, func(ctx context.Context) (*debugv1.PendingResponse, error) {
		return client.Pending(ctx, &debugv1.PendingRequest{})
	})
	remove := func(addresses []string) {
		env.Ask(kit.T("Delete by address"), kit.FormProps{
			Message: &debugv1.DeleteRequest{Addresses: addresses}, Yes: kit.T("Delete"), Tone: style.Danger,
			Hints: map[string]string{"addresses": kit.T("One address per line, exactly as shown after the upload.")},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				asked := m.(*debugv1.DeleteRequest).GetAddresses()
				if len(asked) == 0 {
					return errors.New(kit.T("Enter at least one address."))
				}
				return deleteShared(ctx, env, start.profile, asked, func([]string) { pending.Reload() })
			},
		})
	}
	once(c, func() {
		if len(start.remove) > 0 {
			remove(start.remove)
		}
	})
	return kit.Body(kit.BodyProps{
		About: kit.T("Uploaded reports that are still online. icebath deletes each report when its time is up."), Plain: true,
		Actions: []kit.Action{
			{Label: kit.T("Delete by address"), Key: "a", Tone: style.Danger, Do: func() { remove(nil) }},
			{Label: kit.T("Reload"), Key: "r", Do: pending.Reload},
		},
	}, kit.Load(pending, func(r *debugv1.PendingResponse) element.Node {
		return linkTable(env, start.profile, r.GetLinks(), kit.T("No shared reports are waiting to be deleted."), func([]string) { pending.Reload() })
	}))
})

// profileDefault is a CPU profile's default recording time.
const profileDefault = 30 * time.Second

// processTab writes memory dumps, records CPU profiles for the server's process, and lists the existing dumps.
var processTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	client := diagnosticsv1connect.NewDiagnosticsServiceClient(env.Conn())
	dumps := kit.UseQuery(c, func(ctx context.Context) (*diagnosticsv1.DumpsResponse, error) {
		return client.Dumps(ctx, &diagnosticsv1.DumpsRequest{})
	})
	here := icebath.SameComputer(env.Client.Reach().Server)
	return kit.Body(kit.BodyProps{
		About: kit.T("Record how the server's process uses memory and CPU, to help investigate a problem. The files do not contain any messages."),
		Plain: true,
		Actions: []kit.Action{
			{Label: kit.T("Write a memory dump"), Key: "m", Primary: true, Run: func(ctx context.Context) error {
				answer, err := client.HeapDump(ctx, &diagnosticsv1.HeapDumpRequest{RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				env.Notify(style.Success, kit.T("Memory dump written"), kit.Or(answer.GetDump().GetProfile(), answer.GetDump().GetFacts()))
				dumps.Reload()
				return nil
			}},
			{Label: kit.T("Record a CPU profile"), Key: "u", Do: func() { askProfile(env, client) }},
			{Label: kit.T("Reload"), Key: "r", Do: dumps.Reload},
		},
	}, kit.Load(dumps, func(r *diagnosticsv1.DumpsResponse) element.Node {
		return column(
			kit.Facts(kit.Fact{Label: kit.T("Folder"), Value: r.GetFolder()}),
			lead(kit.Table(kit.TableProps[*diagnosticsv1.Dump]{
				Label: kit.T("Memory dumps"), Items: r.GetDumps(), Empty: kit.T("No memory dumps have been written."),
				Key: dumpKey, Selected: first(r.GetDumps(), dumpKey),
				Columns: []kit.Column[*diagnosticsv1.Dump]{
					{Title: kit.T("Written"), Width: 30, Text: func(d *diagnosticsv1.Dump) string { return kit.When(at(d.GetAt())) }},
					{Title: kit.T("Reason"), Width: style.Fr(1), Text: triggerWord},
					{Title: kit.T("Process"), Width: 10, Align: style.End, Text: func(d *diagnosticsv1.Dump) string { return strconv.Itoa(int(d.GetPid())) }},
					{Title: kit.T("Size"), Width: 12, Align: style.End, Text: func(d *diagnosticsv1.Dump) string { return kit.Size(float64(d.GetSize())) }},
				},
				OnOpen: func(d *diagnosticsv1.Dump) { env.Show(kit.T("Memory dump"), dumpDetail(d)) },
				Actions: func(d *diagnosticsv1.Dump) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Copy the path"), Key: "c", Do: func() { env.Copy(kit.Or(d.GetProfile(), d.GetFacts())) }},
						{Label: kit.T("Show memory facts"), Key: "v", Hidden: !here || d.GetFacts() == "", Run: func(context.Context) error {
							facts, err := os.ReadFile(d.GetFacts())
							if err != nil {
								return errors.New(kit.T("The file %s could not be read.", d.GetFacts()))
							}
							env.Show(kit.T("Memory facts"), component.CodeBlock(component.CodeBlockProps{Code: string(facts), Language: "json"}))
							return nil
						}},
					}
				},
			})),
		)
	}))
})

// dumpKey returns a memory dump's key in the table.
func dumpKey(d *diagnosticsv1.Dump) string {
	return kit.Or(d.GetFacts(), d.GetProfile())
}

// tail returns a path's last element with the n elements before it, to tell paths apart where space is limited.
func tail(path string, n int) string {
	at := len(path)
	for range n + 1 {
		if at = strings.LastIndexByte(path[:at], '/'); at < 0 {
			return path
		}
	}
	return path[at+1:]
}

// triggerWord returns the reason the server wrote a memory dump.
func triggerWord(d *diagnosticsv1.Dump) string {
	switch d.GetTrigger() {
	case diagnosticsv1.Trigger_TRIGGER_MANUAL:
		return kit.T("Requested")
	case diagnosticsv1.Trigger_TRIGGER_HIGH:
		return kit.T("Memory use was high")
	case diagnosticsv1.Trigger_TRIGGER_LAST:
		return kit.T("The server was about to run out of memory")
	}
	return kit.T("Unknown")
}

// dumpDetail shows a memory dump with its file paths.
func dumpDetail(d *diagnosticsv1.Dump) element.Node {
	return component.Selectable(component.SelectableProps{}, component.Col(component.Props{Gap: 1},
		kit.Facts(
			kit.Fact{Label: kit.T("Written"), Value: moment(d.GetAt())},
			kit.Fact{Label: kit.T("Reason"), Value: triggerWord(d)},
			kit.Fact{Label: kit.T("Process"), Value: strconv.Itoa(int(d.GetPid()))},
			kit.Fact{Label: kit.T("Size"), Value: kit.Size(float64(d.GetSize()))},
			kit.Fact{Label: kit.T("Heap profile"), Value: kit.Or(d.GetProfile(), kit.T("Only the memory facts were written."))},
			kit.Fact{Label: kit.T("Memory facts"), Value: d.GetFacts()},
		),
		kit.Quiet(kit.T("Open the heap profile with go tool pprof on the server's computer, or send both files to support.")),
	))
}

// askProfile asks for a recording time and then records a CPU profile.
func askProfile(env *kit.Env, client diagnosticsv1connect.DiagnosticsServiceClient) {
	env.Ask(kit.T("Record a CPU profile"), kit.FormProps{
		Message: &diagnosticsv1.CpuProfileRequest{Duration: durationpb.New(profileDefault)}, Yes: kit.T("Record"),
		Labels: map[string]string{"duration": kit.T("Duration")},
		Hints:  map[string]string{"duration": kit.T("For example, 30s or 2m. At most 10 minutes.")},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			recordProfile(env, client, m.(*diagnosticsv1.CpuProfileRequest))
			return nil
		},
	})
}

// recordProfile records a CPU profile as a task and shows the result when it is done.
func recordProfile(env *kit.Env, client diagnosticsv1connect.DiagnosticsServiceClient, request *diagnosticsv1.CpuProfileRequest) {
	span := request.GetDuration().AsDuration()
	if span <= 0 {
		span = profileDefault
	}
	env.Task(kit.Task{Title: kit.T("Record a CPU profile"), Run: func(ctx context.Context, log *kit.Log) error {
		log.Line(kit.T("Recording the server's CPU use for %s.", kit.Span(span)))
		watching, stop := context.WithCancel(ctx)
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			started, tick := time.Now(), time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				log.Progress(kit.T("Recording"), min(time.Since(started).Seconds(), span.Seconds()), span.Seconds())
				select {
				case <-watching.Done():
					return
				case <-tick.C:
				}
			}
		}()
		answer, err := client.CpuProfile(ctx, request)
		stop()
		<-ended
		if err != nil {
			return err
		}
		log.Say(style.Success, kit.T("The profile was saved to %s.", answer.GetPath()))
		env.Push(kit.T("CPU profile"), profilePage(answer))
		return nil
	}})
}

// profilePage shows a CPU profile's path and its busiest functions.
var profilePage = component.New(func(c *state.Ctx, r *diagnosticsv1.CpuProfileResponse) element.Node {
	env := kit.Use(c)
	var continuous element.Node
	if r.GetContinuous() {
		continuous = kit.Banner(style.Primary,
			kit.T("Your settings record a CPU profile continuously, so this summarizes the existing recording instead of a new one."))
	}
	share := func(d *durationpb.Duration) string {
		took := d.AsDuration()
		if total := r.GetSampled().AsDuration(); total > 0 {
			return kit.T("%s (%.0f%%)", kit.Span(took.Round(time.Millisecond)), 100*float64(took)/float64(total))
		}
		return kit.Span(took.Round(time.Millisecond))
	}
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Copy the path"), Key: "c", Do: func() { env.Copy(r.GetPath()) }},
	}},
		continuous,
		kit.Facts(
			kit.Fact{Label: kit.T("Recording time"), Value: kit.Span(r.GetRecorded().AsDuration().Round(time.Millisecond))},
			kit.Fact{Label: kit.T("CPU time used"), Value: kit.Span(r.GetSampled().AsDuration().Round(time.Millisecond))},
			kit.Fact{Label: kit.T("Profile"), Value: r.GetPath(), Hint: kit.T("Open it with go tool pprof on the server's computer.")},
			kit.Fact{Label: kit.T("Summary"), Value: r.GetText()},
		),
		lead(kit.Table(kit.TableProps[*diagnosticsv1.Function]{
			Label: kit.T("Busiest functions"), Items: r.GetFunctions(), Filter: true, NoSort: true,
			Empty: kit.T("The process was idle, so no functions were recorded."),
			Columns: []kit.Column[*diagnosticsv1.Function]{
				{Title: kit.T("Function"), Width: style.Fr(3), Text: func(f *diagnosticsv1.Function) string { return tail(f.GetName(), 0) }},
				{Title: kit.T("Location"), Width: style.Fr(2), Quiet: true, Text: func(f *diagnosticsv1.Function) string { return tail(f.GetPlace(), 1) }},
				{Title: kit.T("Own time"), Width: 24, Align: style.End, Text: func(f *diagnosticsv1.Function) string { return share(f.GetFlat()) }},
				{Title: kit.T("Including calls"), Width: 24, Align: style.End, Text: func(f *diagnosticsv1.Function) string { return share(f.GetCumulative()) }},
			},
			OnOpen: func(f *diagnosticsv1.Function) {
				env.Show(kit.T("Function"), component.Selectable(component.SelectableProps{}, kit.Facts(
					kit.Fact{Label: kit.T("Name"), Value: f.GetName()},
					kit.Fact{Label: kit.T("Location"), Value: f.GetPlace()},
					kit.Fact{Label: kit.T("Own time"), Value: share(f.GetFlat())},
					kit.Fact{Label: kit.T("Including calls"), Value: share(f.GetCumulative())},
				)))
			},
		})),
	)
})
