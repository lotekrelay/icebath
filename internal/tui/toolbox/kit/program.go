package kit

import (
	"cmp"
	"context"
	"slices"

	icebath "github.com/lotekrelay/icebath-server/v2"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Program is a program the server downloads, installs and runs itself, such as the browser of the agent, with its install.
type Program struct {
	name string
	link.Data[*packagesv1.Program]
	run link.Doing[string, Installing]
}

// Installing is what an install or a check said so far.
type Installing struct {
	Now   string   // What it does at the moment.
	Lines []string // What it said, the newest last.
}

// UseProgram is a hook for the program with a name of PackageService. done runs once an install or a repair worked.
func UseProgram(c *state.Ctx, name string, done func()) Program {
	p := Program{name: name}
	p.Data = link.Load(c, func(ctx context.Context, conn link.Conn) (*packagesv1.Program, error) {
		all, err := packagesv1connect.NewPackageServiceClient(conn).List(ctx, &packagesv1.ListRequest{})
		if err != nil {
			return nil, err
		}
		at := slices.IndexFunc(all.GetPrograms(), func(x *packagesv1.Program) bool { return x.GetName() == name })
		if at < 0 {
			return nil, link.Outcome{Tone: link.Broke, Said: "The server knows no program " + name + "."}
		}
		return all.GetPrograms()[at], nil
	}, name)
	reload := p.Reload
	p.run = link.Task(c, link.Job[string, Installing]{Name: "Install " + name, Inline: true,
		Done: func(string, link.Outcome) { reload(); done() },
		Run: link.Drain(func(ctx context.Context, conn link.Conn, verb string) (icebath.Stream[packagesv1.Event], error) {
			client := packagesv1connect.NewPackageServiceClient(conn)
			if verb == "check" {
				return client.Check(ctx, &packagesv1.CheckRequest{Names: []string{name}})
			}
			return client.Install(ctx, &packagesv1.InstallRequest{Names: []string{name}})
		}, installing)})
	return p
}

// installing adds an event to what an install said. The done event ends it.
func installing(_ string, now Installing, event *packagesv1.Event) (Installing, *link.Outcome) {
	say := func(text string) {
		// The server says why something failed in more than one event, and once is enough.
		if text = Plain(text); text != "" && !slices.Contains(now.Lines, text) {
			now.Lines = append(slices.Clip(now.Lines), text)
		}
	}
	switch kind := event.GetKind().(type) {
	case *packagesv1.Event_Line:
		say(kind.Line.GetText())
	case *packagesv1.Event_Progress:
		now.Now = Plain(kind.Progress.GetText())
	case *packagesv1.Event_Warning:
		say(kind.Warning)
	case *packagesv1.Event_Refusal:
		say(kind.Refusal)
	case *packagesv1.Event_Step:
		if !kind.Step.GetOk() {
			say(kind.Step.GetDetail())
		}
	case *packagesv1.Event_Done:
		now.Now = ""
		if kind.Done.GetOk() {
			out := link.Outcome{} // The row says that it is installed.
			if len(now.Lines) > 0 {
				out.Said = now.Lines[len(now.Lines)-1]
			}
			return now, &out
		}
		why := kind.Done.GetError()
		for _, step := range kind.Done.GetFailed() {
			why = cmp.Or(why, step.GetDetail())
		}
		if why == "" && len(now.Lines) > 0 {
			why = now.Lines[len(now.Lines)-1]
		}
		out := link.Judge(false, Plain(why), "")
		return now, &out
	}
	return now, nil
}

// Row is the program as a line of a list.
func (p Program) Row() ui.Row {
	x, ok := p.Value()
	switch {
	case p.run.Pending():
		return ui.Row{State: ui.Working, Name: cmp.Or(x.GetTitle(), p.name), About: x.GetAbout(), Status: "Installing"}
	case !ok && p.Phase() == link.Loading:
		return ui.Row{State: ui.Working, Name: p.name, Status: "Loading"}
	case !ok:
		return ui.Row{State: ui.Failed, Name: p.name, Status: "Unknown"}
	}
	row := ui.Row{Name: x.GetTitle(), About: x.GetAbout()}
	switch x.GetState() {
	case packagesv1.State_STATE_CURRENT, packagesv1.State_STATE_SYSTEM:
		row.State, row.Status = ui.Good, "Installed"
	case packagesv1.State_STATE_OUTDATED:
		row.State, row.Status = ui.Attention, "Out of date"
	case packagesv1.State_STATE_BROKEN:
		row.State, row.Status = ui.Failed, "Broken"
	case packagesv1.State_STATE_UNSUPPORTED:
		row.State, row.Status = ui.Off, "Not for this computer"
	default:
		row.State, row.Status = ui.Off, "Not installed"
	}
	if out, over := p.run.Outcome(); over && !out.OK() {
		row.State, row.Status = ui.Failed, "Install failed"
	}
	return row
}

// Commands returns what can be done with the program now, as the server lists it, with key for the first one.
func (p Program) Commands(key string) []ui.Command {
	if p.run.Pending() {
		return []ui.Command{ui.Can("Stop the install", key, p.run.Cancel)}
	}
	x, _ := p.Value()
	var all []ui.Command
	for _, a := range x.GetActions() {
		label := map[string]string{"install": "Install " + x.GetTitle(), "check": "Check and repair"}[a.GetVerb()]
		if label == "" {
			continue // The Programs page has the rest.
		}
		k := ui.Do(label, key, p.run, a.GetVerb())
		k.Description, key = a.GetAbout(), ""
		all = append(all, k)
	}
	return all
}

// Detail shows the program and how its install goes.
func (p Program) Detail() element.Node {
	return Stack(ui.Outcome(p.run), p.progress(), ui.Show(p.Data, func(x *packagesv1.Program) element.Node {
		facts := []ui.Fact{{Label: "What it is", Value: x.GetAbout()}}
		if x.GetUnsupported() != "" {
			facts = append(facts, ui.Fact{Label: "Not for this computer", Value: x.GetUnsupported(), State: ui.Off})
		}
		if v := x.GetVersion(); v != "" {
			facts = append(facts, ui.Fact{Label: "Version", Value: v})
		}
		if x.GetSystem() != "" {
			facts = append(facts, ui.Fact{Label: "Where", Value: x.GetSystem()})
		}
		if x.GetNote() != "" {
			facts = append(facts, ui.Fact{Label: "What to know", Value: x.GetNote()})
		}
		return ui.Sheet(facts...)
	}))
}

// tail is how many lines of an install show. The Programs page has them all.
const tail = 12

func (p Program) progress() element.Node {
	s := p.run.State()
	_, over := p.run.Outcome()
	if !p.run.Pending() && !over {
		return nil
	}
	var now element.Node
	if p.run.Pending() {
		now = component.Spinner(component.SpinnerProps{Label: cmp.Or(s.Now, "Starting")})
	}
	out, _ := p.run.Outcome()
	lines := slices.DeleteFunc(slices.Clone(s.Lines), func(line string) bool { return over && line == out.Said }) // The outcome above says it.
	lines = lines[max(0, len(lines)-tail):]
	if now == nil && len(lines) == 0 {
		return nil
	}
	said := make([]element.Node, len(lines))
	for i, line := range lines {
		said[i] = ui.Quiet(line, ui.Prose)
	}
	return Stack(now, component.Col(component.Props{}, said...))
}
