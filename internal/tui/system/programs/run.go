package programs

import (
	"context"
	"fmt"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The verbs of a run. The server gives those of a program in Program.actions, and clean works on no program.
const (
	install = "install"
	check   = "check"
	update  = "update"
	pin     = "pin"
	reset   = "reset"
	remove  = "remove"
	env     = "env"
	clean   = "clean"
)

// work is one run to start: a verb with what it works on.
type work struct {
	verb    string
	name    string // The program. Empty works on every program the verb covers.
	version string // The version to pin.
	again   bool   // Installs the program again although it works.
	title   string // The question to ask first, empty to ask nothing.
	text    string // What the work means.
}

// doing names the work while it runs.
func (w work) doing() string {
	what := map[string]string{install: "Installing", check: "Checking", update: "Updating", pin: "Pinning", reset: "Resetting", remove: "Removing",
		clean: "Cleaning up"}[w.verb]
	switch {
	case w.verb == clean:
		return what
	case w.name != "":
		return what + " " + w.name
	case w.verb == install:
		return "Installing what is missing"
	}
	return what + " every program"
}

func (w work) ask() *link.Question {
	if w.title == "" {
		return nil
	}
	return &link.Question{Title: w.title, Text: w.text, Yes: labels[w.verb], Danger: w.verb == remove || w.verb == clean}
}

// open starts the run. An install goes without a request ID, because the server finishes one that has an ID although the person stopped it.
func (w work) open(ctx context.Context, conn link.Conn) (icebath.Stream[packagesv1.Event], error) {
	var names []string
	if w.name != "" {
		names = []string{w.name}
	}
	client := packagesv1connect.NewPackageServiceClient(conn)
	switch w.verb {
	case check:
		return client.Check(ctx, &packagesv1.CheckRequest{Names: names})
	case update:
		return client.Update(ctx, &packagesv1.UpdateRequest{Names: names})
	case pin, reset:
		return client.Pin(ctx, &packagesv1.PinRequest{Name: w.name, Version: strings.TrimSpace(w.version)})
	case remove:
		return client.Remove(ctx, &packagesv1.RemoveRequest{Names: names})
	case clean:
		return client.Clean(ctx, &packagesv1.CleanRequest{})
	}
	return client.Install(ctx, &packagesv1.InstallRequest{Names: names, Again: w.again})
}

// line is a line of a run with what it is.
type line struct {
	text string
	tone packagesv1.Tone
}

// progress is what a run said so far.
type progress struct {
	lines   []line
	now     *packagesv1.Progress
	failed  []*packagesv1.Step
	worked  []string // The programs whose step succeeded, with what it did.
	warned  []string
	refused string
}

// say adds text, which can come from a download source or a tool, without its control characters.
func (p *progress) say(text string, tone packagesv1.Tone) {
	for part := range strings.SplitSeq(strings.TrimRight(safetext.CleanText(text), "\n"), "\n") {
		p.lines = append(slices.Clip(p.lines), line{part, tone})
	}
}

// of returns the lines with a tone, each once.
func (p progress) of(tone packagesv1.Tone) []string {
	var all []string
	for _, l := range p.lines {
		if l.tone == tone && !slices.Contains(all, l.text) {
			all = append(all, l.text)
		}
	}
	return all
}

// follow adds an event of the run to its progress. The done event ends the run.
func follow(w work, p progress, event *packagesv1.Event) (progress, *link.Outcome) {
	switch kind := event.GetKind().(type) {
	case *packagesv1.Event_Line:
		p.say(kind.Line.GetText(), kind.Line.GetTone())
	case *packagesv1.Event_Progress:
		if p.now = kind.Progress; p.now.GetText() == "" {
			p.now = nil
		}
	case *packagesv1.Event_Step:
		p.now = nil
		if did := strings.TrimSpace(kind.Step.GetName() + " " + reason(kind.Step)); kind.Step.GetOk() && !slices.Contains(p.worked, did) {
			p.worked = append(slices.Clip(p.worked), did)
		}
		p.fail(kind.Step)
	case *packagesv1.Event_Warning:
		p.warned = append(slices.Clip(p.warned), safetext.CleanText(kind.Warning))
	case *packagesv1.Event_Refusal:
		p.refused = safetext.CleanText(kind.Refusal)
	case *packagesv1.Event_Done:
		p.now = nil
		for _, step := range kind.Done.GetFailed() {
			p.fail(step)
		}
		out := p.outcome(w, kind.Done)
		return p, &out
	}
	return p, nil
}

// fail keeps a failed step with the end of its log, once.
func (p *progress) fail(step *packagesv1.Step) {
	if step.GetOk() || slices.ContainsFunc(p.failed, func(s *packagesv1.Step) bool { return s.GetName() == step.GetName() && s.GetLog() == step.GetLog() }) {
		return
	}
	p.failed = append(slices.Clip(p.failed), step)
	if step.GetLogTail() != "" {
		p.say("The end of the log of "+step.GetName()+":", packagesv1.Tone_TONE_STEP)
		p.say(step.GetLogTail(), packagesv1.Tone_TONE_DETAIL)
	}
}

// said is how many sentences an outcome shows. The rest are in the lines of the run.
const said = 3

// outcome says how the run went from everything it sent.
func (p progress) outcome(w work, done *packagesv1.Done) link.Outcome {
	if done.GetOk() {
		if len(p.warned) > 0 {
			return link.Outcome{Tone: link.Warned, Said: few(p.warned)}
		}
		if good := p.of(packagesv1.Tone_TONE_GOOD); len(good) > 0 {
			return link.Did(good[len(good)-1])
		}
		if len(p.lines) > 0 {
			return link.Outcome{Tone: link.Note, Said: p.lines[len(p.lines)-1].text}
		}
		return link.Did("There was nothing to do.")
	}
	if len(p.failed) > 1 && done.GetError() == "" {
		names := make([]string, len(p.failed))
		for i, step := range p.failed {
			names[i] = step.GetName()
		}
		const most = 6
		count := fmt.Sprintf("%d programs failed: ", len(names))
		if len(names) > most {
			count = fmt.Sprintf("%d programs failed, such as ", len(names))
		}
		out := link.Outcome{Tone: link.Broke, Said: count + strings.Join(names[:min(len(names), most)], ", ") + ".",
			Detail: "The first one, " + names[0] + ": " + strings.TrimSuffix(reason(p.failed[0]), ".") + ".", Next: "Show everything has the rest."}
		if len(p.worked) > 0 && w.name == "" {
			// A run over every program did its work for some of them.
			out.Tone, out.Said = link.Warned, "Done: "+strings.Join(p.worked[:min(len(p.worked), most)], ", ")+".\n"+out.Said
		}
		return out
	}
	why := p.of(packagesv1.Tone_TONE_BAD)
	if done.GetError() != "" {
		why = append([]string{safetext.CleanText(done.GetError())}, why...)
	}
	if len(why) == 0 {
		for _, step := range p.failed {
			why = append(why, step.GetName()+": "+reason(step))
		}
	}
	if p.refused != "" && !slices.Contains(why, p.refused) {
		why = append(why, p.refused)
	}
	return link.Judge(false, few(why), "")
}

// reason is what a step says about itself, without its name in front, which stands beside it.
func reason(step *packagesv1.Step) string {
	return strings.TrimPrefix(safetext.CleanText(step.GetDetail()), step.GetName()+": ")
}

func few(all []string) string {
	if len(all) > said {
		all = append(slices.Clone(all[:said]), "Show everything has the rest.")
	}
	return strings.Join(all, "\n")
}

// runs is the one run a page has at a time.
type runs = link.Doing[work, progress]

type panelProps struct {
	run    runs
	reveal func()
}

// panel shows the run under way, or how the last one went, until the person hides it.
var panel = component.New(func(c *state.Ctx, p panelProps) element.Node {
	on, going := p.run.On()
	all := ui.Can("Show everything", "w", p.reveal)
	if !going {
		out, over := p.run.Outcome()
		if !over || out.Text() == "" {
			ui.UseCommands(c)
			return nil
		}
		commands := []ui.Command{ui.Can("Hide", "h", p.run.Clear)}
		if len(p.run.State().lines) > 0 {
			commands = append([]ui.Command{all}, commands...)
		}
		ui.UseCommands(c, commands...)
		return component.Row(component.Props{ColumnGap: 2, FlexShrink: style.Off, AlignItems: style.Start},
			component.Col(component.Props{Style: ui.Fill}, ui.Outcome(p.run)), ui.Buttons(false, commands...))
	}
	commands := []ui.Command{ui.Can("Stop", "x", p.run.Cancel), all}
	ui.UseCommands(c, commands...)
	now, lines := p.run.State().now, p.run.State().lines
	var bar element.Node
	step := now.GetText()
	if now.GetTotal() > 0 {
		bar = component.Progress(component.ProgressProps{Label: step, Value: float64(now.GetDone()), Max: float64(now.GetTotal()), Style: style.Style{MaxWidth: 60}})
	}
	if step == "" && len(lines) > 0 {
		step = lines[len(lines)-1].text
	}
	return component.Row(component.Props{ColumnGap: 2, FlexShrink: style.Off, AlignItems: style.Start},
		component.Col(component.Props{Style: ui.Fill}, ui.Status(ui.Working, on.doing()), bar, ui.Quiet(safetext.CleanText(step), ui.Line)),
		ui.Buttons(false, commands...))
})

type readerProps struct {
	title string
	lines []line
	quiet string // What shows in place of no lines.
	close func()
}

// reader shows the lines of a run or of a log in a dialog. It keeps to the newest line until the person scrolls.
var reader = component.New(func(c *state.Ctx, p readerProps) element.Node {
	t := state.Use(c, app.Theme)
	at := state.UseRef[*element.Host](c, nil)
	state.UseEffect(c, func() state.Cleanup {
		at.Current.Focus()
		return nil
	}, state.OnMount)
	ink := map[packagesv1.Tone]style.Ink{packagesv1.Tone_TONE_STEP: {FG: t.FGHighlight, Attrs: style.Bold}, packagesv1.Tone_TONE_GOOD: {FG: t.Success},
		packagesv1.Tone_TONE_WARN: {FG: t.Warning}, packagesv1.Tone_TONE_BAD: {FG: t.Danger}, packagesv1.Tone_TONE_DETAIL: {FG: t.FGSecondary}}
	content := make([]string, len(p.lines))
	for i, l := range p.lines {
		content[i] = l.text
	}
	if len(content) == 0 {
		content = []string{p.quiet}
	}
	return ui.Dialog(component.DialogProps{Title: p.title, Width: style.Clamp(40, style.Full-6, 120), Height: style.Clamp(8, style.Full-4, style.Cells(min(max(len(content)+5, 12), 34))),
		Open: state.Bind(true, func(bool) { p.close() })},
		component.Stream(component.StreamProps{Props: component.Props{Label: p.title, Ref: at, Style: style.Merge(ui.Fill, style.Style{TextWrap: style.WrapWord})}, Content: content,
			Lines: component.Lines{Highlights: func(i int, content string) []text.Range {
				if i >= len(p.lines) || p.lines[i].tone == packagesv1.Tone_TONE_UNSPECIFIED {
					return nil
				}
				return []text.Range{{End: len(content), Ink: ink[p.lines[i].tone]}}
			}}}))
})
