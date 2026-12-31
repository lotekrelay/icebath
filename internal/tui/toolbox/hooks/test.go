package hooks

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	icebath "github.com/lotekrelay/icebath-server/v2"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type testProps struct {
	entry entry
	by    map[string]*hooksv1.Point
	shut  func()
}

// trial is one test: the event it is for, and the tool and the fields of the sample call.
type trial struct {
	target
	about, tool, payload string
}

// found is what the hooks of a test did. A webhook says all in the outcome.
type found struct{ runs []*hooksv1.Tested }

// went says how a run of a hook ended.
func went(r *hooksv1.Run) (ui.State, string) {
	switch {
	case r.GetError() != "":
		return ui.Failed, "It did not start. " + kit.Plain(r.GetError())
	case r.GetTimedOut():
		return ui.Failed, "It ran out of time"
	case r.GetExited() && r.GetExitCode() != 0:
		return ui.Failed, fmt.Sprintf("It ended with exit code %d", r.GetExitCode())
	case r.GetExited():
		return ui.Good, "It ended with exit code 0"
	}
	return ui.Failed, "It was stopped before it ended"
}

// try runs a test.
func try(ctx context.Context, w *icebath.Client, t trial, tell func(found)) (link.Outcome, error) {
	client := hooksv1connect.NewHooksServiceClient(link.ConnOf(ctx, w))
	var done *hooksv1.TestResponse
	var err error
	switch t.kind {
	case "webhook":
		sent, err := client.TestWebhook(ctx, &hooksv1.TestWebhookRequest{Key: t.name, Event: t.about, RequestId: rand.Text()})
		if err != nil {
			return link.Outcome{}, err
		}
		out := link.Judge(sent.GetOk(), kit.Plain(sent.GetSaid()), "")
		if sent.GetPaused() {
			out.Tone = link.Warned
		}
		return out, nil
	case "folder":
		done, err = client.TestFolder(ctx, &hooksv1.TestFolderRequest{Name: t.name, Event: t.about, RequestId: rand.Text()})
	default:
		done, err = client.Test(ctx, &hooksv1.TestRequest{Event: t.event, Command: t.name, Tool: t.tool, Payload: t.payload, RequestId: rand.Text()})
	}
	if err != nil {
		return link.Outcome{}, err
	}
	tell(found{runs: done.GetRuns()})
	for _, r := range done.GetRuns() {
		if at, said := went(r.GetRun()); r.GetRun() != nil && at == ui.Failed {
			return link.Outcome{Tone: link.Broke, Said: said + "."}, nil
		}
	}
	if len(done.GetRuns()) == 0 {
		return link.Outcome{Tone: link.Broke, Said: "Nothing ran."}, nil
	}
	return link.Outcome{}, nil
}

// testing is the dialog that tests a hook, a folder or a webhook.
func testing(p testProps) element.Node {
	return kit.Reading("Test "+p.entry.name(), p.shut, trying(p))
}

// trying runs what it is about against a sample of its event and shows its exit code and all it wrote.
var trying = component.New(func(c *state.Ctx, p testProps) element.Node {
	words := link.Words(c)
	first := trial{target: targetOf(p.entry)}
	if events := p.entry.events(); len(events) > 0 {
		first.about = events[0]
	}
	want := state.UseBinding(c, state.Default(first))
	run := link.Task(c, link.Job[trial, found]{Name: "Test the hook", Inline: true, Run: try})
	again := ui.Do("Run it", "ctrl+r", run, want.Get())

	var fields []element.Node
	if events := p.entry.events(); len(events) > 1 {
		options := make([]component.Choice[string], len(events))
		for i, name := range events {
			options[i] = kit.Option(name, kit.Plain(cmp.Or(p.by[name].GetTitle(), name)), kit.Plain(p.by[name].GetAbout()))
		}
		fields = append(fields, kit.Choose("Event", "", want.Field(func(t *trial) *string { return &t.about }), nil, options...))
	}
	if p.entry.hook.GetTool() {
		fields = append(fields, kit.Entry{Label: "Tool of the sample call", Example: "One the hook covers", First: true}.In(want.Field(func(t *trial) *string { return &t.tool })))
	}
	if p.entry.hook != nil {
		fields = append(fields, kit.Entry{Label: "Fields of the sample event", Example: `{"args": {"command": "ls"}}`, First: !p.entry.hook.GetTool(), Hint: "JSON that takes the place of what the sample holds. Empty sends the sample as it is."}.In(want.Field(func(t *trial) *string { return &t.payload })))
	}
	ui.UseCommands(c, again)
	var busy, asked, how element.Node
	if run.Pending() {
		busy = ui.Status(ui.Working, "Running")
	}
	if len(fields) > 0 {
		asked = component.Col(component.Props{FlexShrink: style.Off, Gap: 1}, fields...)
	}
	if len(run.State().runs) == 0 { // A run says itself how it ended.
		how = ui.Outcome(run)
	}
	about := "It really runs, whether or not it is allowed, with a sample of its event."
	if p.entry.webhook != nil {
		about = "This sends a real request with a sample of its event."
	}
	return component.Form(component.FormProps[struct{}]{Style: ui.Fill,
		Action: func(context.Context, struct{}) error { run.Run(want.Get()); return nil },
		Render: func(state.Binding[struct{}]) element.Node {
			return component.Col(ui.Filling(component.Props{Gap: 1}),
				ui.Quiet(about, ui.Prose),
				asked, ui.Buttons(false, again), busy, how,
				component.ScrollView(component.ScrollViewProps{Label: "What it did", Style: ui.Fill}, results(words, run.State())))
		}})
})

func results(words *lang.Language, f found) element.Node {
	all := make([]element.Node, 0, len(f.runs))
	for _, r := range f.runs {
		if r.GetRun() == nil {
			all = append(all, ui.Status(ui.Attention, "It did not run. "+kit.Plain(r.GetSkipped())))
			continue
		}
		all = append(all, ran(words, r.GetTool(), r.GetRun()))
	}
	return kit.Stack(all...)
}

// ran shows a run of a hook with everything it wrote.
func ran(words *lang.Language, tool string, r *hooksv1.Run) element.Node {
	at, said := went(r)
	var facts kit.Facts
	facts.Mark(at, "How it ended", said, "It took "+words.Span(r.GetTook().AsDuration().Round(time.Millisecond))+".")
	facts.Add("Sample call of", tool)
	facts.Add("What it told icebath", r.GetDirective())
	parts := []element.Node{ui.Sheet(facts...)}
	wrote := func(title, text string) {
		if text != "" {
			parts = append(parts, kit.Section(title, component.Text(kit.Plain(strings.TrimRight(text, "\n")), style.Style{TextWrap: style.WrapWord})))
		}
	}
	wrote("Output", r.GetStdout())
	wrote("Errors it wrote", r.GetStderr())
	if r.GetStdout()+r.GetStderr() == "" {
		parts = append(parts, ui.Quiet("It wrote nothing."))
	}
	if r.GetTruncated() {
		parts = append(parts, ui.Status(ui.Attention, "It wrote more than the server keeps, so the rest is missing."))
	}
	return kit.Stack(parts...)
}

type checkProps struct {
	hook *hooksv1.Hook // The hook to check, nil for every shell hook.
	by   map[string]*hooksv1.Point
	shut func()
}

// checking has the server check hooks: whether each can start, may run and changed, and what an allowed one does with a sample.
var checking = component.New(func(c *state.Ctx, p checkProps) element.Node {
	words := link.Words(c)
	checked := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*hooksv1.Checked, error) {
		all, err := hooksv1connect.NewHooksServiceClient(conn).Check(ctx, &hooksv1.CheckRequest{Event: p.hook.GetEvent(), Command: p.hook.GetCommand(), RequestId: rand.Text()})
		return all.GetChecks(), err
	}, p.hook.GetEvent(), p.hook.GetCommand())
	return kit.Reading("Hooks checked", p.shut, ui.Show(checked, func(all []*hooksv1.Checked) element.Node {
		return ui.Browse(ui.Browser[*hooksv1.Checked]{Label: "Checked hooks", Items: all, Key: func(k *hooksv1.Checked) string { return k.GetEvent() + "\x00" + k.GetCommand() },
			Row: func(k *hooksv1.Checked) ui.Row {
				r := ui.Row{State: ui.Good, Name: kit.Plain(short(k.GetCommand())), About: kit.Plain(cmp.Or(p.by[k.GetEvent()].GetTitle(), k.GetEvent())), Status: "in order"}
				if n := k.GetProblems(); n > 0 {
					r.State, r.Status = ui.Failed, words.N(int(n), "%s problem", "%s problems", words.Number(n))
				}
				return r
			},
			Commands: func(*hooksv1.Checked) []ui.Command {
				return []ui.Command{ui.Can("Check again", "r", checked.Reload)}
			},
			Detail: func(k *hooksv1.Checked) element.Node {
				var facts kit.Facts
				facts.Add("Command", k.GetCommand())
				if k.GetRunnable() {
					facts.Mark(ui.Good, "Can start", "Yes")
				} else {
					facts.Mark(ui.Failed, "Can start", "No", k.GetUnrunnable())
				}
				switch {
				case !k.GetAllowed():
					facts.Mark(ui.Attention, "May run", "No", "Allow it, and it runs with its event.")
				case !k.GetListed():
					facts.Mark(ui.Attention, "May run", "Yes, but not from the list of approvals", "Automatic approval lets it, or an approval that ends with the server.")
				default:
					facts.Mark(ui.Good, "May run", "Yes", kit.At(words, k.GetApprovedAt()))
				}
				if k.GetChanged() {
					facts.Mark(ui.Attention, "Script", "Changed since you allowed it", kit.At(words, k.GetChangedNow()))
				} else if k.GetCompared() {
					facts.Mark(ui.Good, "Script", "As it was when you allowed it")
				}
				if k.GetOutput() == "invalid" {
					facts.Mark(ui.Failed, "Its answer", "icebath cannot read it", "A hook answers with JSON, or with nothing.")
				}
				var run element.Node
				if k.GetRun() != nil {
					run = kit.Section("With a sample of its event", ran(words, "", k.GetRun()))
				}
				return kit.Stack(ui.Sheet(facts...), run)
			},
			Empty: ui.Empty("Nothing to check", "This profile has no shell hook.", ui.Can("Close", "", p.shut))})
	}))
})
