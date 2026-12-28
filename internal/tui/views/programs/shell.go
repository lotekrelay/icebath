package programs

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	linesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1/linesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// lineShell is the setting for the shell that runs typed lines.
const lineShell = "terminal.line_shell"

// lineRun is a command line and the session, folder and shell to run it in.
type lineRun struct {
	session string
	folder  string // Working folder when there is no session
	shell   string // Shell that runs the line. Empty means the shell from the settings.
	line    string
}

// shell is the view for single command lines. It shows a field for typing a line and a table of previous lines. Its argument is the
// field's initial text.
var shell = component.New(func(c *state.Ctx, arg string) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	client := linesv1connect.NewLineServiceClient(env.Conn())
	typed, setTyped := state.UseState(c, strings.TrimSpace(arg))
	picked, setPicked := state.UseState(c, "")
	folder, setFolder := state.UseState(c, workFolder(env, kit.Session{}))
	// Lines that ran without a session are only kept here.
	loose, addLoose := state.UseReducer(c, func(all []*linesv1.Line, l *linesv1.Line) []*linesv1.Line {
		return append(slices.Clone(all), l)
	}, nil)
	kept := kit.UseQuery(c, func(ctx context.Context) (*linesv1.ListResponse, error) {
		if session.ID == "" {
			return nil, nil
		}
		return client.List(ctx, &linesv1.ListRequest{SessionId: session.ID, Profile: session.Profile})
	}, session.ID, session.Profile)

	run := func(line string) {
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}
		request := lineRun{session: session.ID, folder: folder, shell: picked, line: line}
		env.Task(kit.Task{Title: line, Run: func(ctx context.Context, log *kit.Log) error {
			ended, err := runLine(ctx, client, request, session.Profile, log)
			if ended != nil && request.session == "" {
				addLoose(ended)
			}
			kept.Reload()
			return err
		}})
	}
	lines := loose
	where := folder
	about := kit.T("There is no session yet, so commands run in the folder below and are only kept while this view is open.")
	if session.ID != "" {
		lines = kept.Value.GetLines()
		where = session.Folder
		about = kit.T("Commands run in the working folder for the session \"%s\" and are kept with the session. The agent does not see them.",
			kit.Or(session.Title, session.ID))
	}
	lines = slices.Clone(lines)
	slices.Reverse(lines)

	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{
		{Label: kit.T("Shell"), Key: "s", Do: func() {
			env.PickOption(kit.OptionPick{Title: kit.T("Shell for these commands"), Picks: "shell", Key: lineShell,
				Pick: func(_ context.Context, o *configv1.Option) error {
					setPicked(o.GetValue())
					return nil
				}})
		}},
		{Label: kit.T("Folder"), Key: "f", Hidden: session.ID != "", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Folder for these commands"), Label: kit.T("Folder"), Value: folder, Yes: kit.T("Use"),
				Hint: kit.T("A folder on the server's computer."),
				Submit: func(_ context.Context, path string) error {
					setFolder(located(env, folder, path))
					return nil
				},
			})
		}},
		{Label: kit.T("Reload"), Key: "r", Hidden: session.ID == "", Do: kept.Reload},
	}},
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
			component.Input(component.InputProps{TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: kit.T("Command"), AutoFocus: true, Style: kit.Fill},
					Value: state.Bind(typed, setTyped),
				},
				Placeholder: "git status",
				OnSubmit: func(line string) {
					run(line)
					setTyped("")
				},
			}}),
		),
		kit.Facts(
			kit.Fact{Label: kit.T("Folder"), Value: kit.Or(where, kit.T("Choose a folder with \"Folder\"."))},
			kit.Fact{Label: kit.T("Shell"), Value: kit.Or(picked, kit.T("From the settings"))},
		),
		kit.Load(kept, func(*linesv1.ListResponse) element.Node {
			return kit.Table(kit.TableProps[*linesv1.Line]{
				Label: kit.T("Commands"), Group: kit.T("This command"), Items: lines, NoSort: true,
				Key:   func(l *linesv1.Line) string { return strconv.FormatInt(at(l.GetTime()).UnixNano(), 10) },
				Empty: kit.T("No commands have run yet. Type a command above and press Enter."),
				Columns: []kit.Column[*linesv1.Line]{
					{Title: kit.T("When"), Width: 18, Quiet: true, Text: func(l *linesv1.Line) string { return kit.Short(at(l.GetTime())) }},
					{Title: kit.T("Command"), Width: style.Fr(3), Text: func(l *linesv1.Line) string { return clean(l.GetCommand()) }},
					{Title: kit.T("Result"), Width: style.Fr(2), Text: func(l *linesv1.Line) string { return first(lineEnd(l)) },
						Tone: func(l *linesv1.Line) style.Tone { return second(lineEnd(l)) }},
				},
				OnOpen: func(l *linesv1.Line) { env.Push(clean(l.GetCommand()), linePage(l)) },
				Actions: func(l *linesv1.Line) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Run again"), Key: "x", Do: func() { run(l.GetCommand()) }},
						{Label: kit.T("Edit"), Key: "e", Do: func() { setTyped(l.GetCommand()) }},
						{Label: kit.T("Copy the output"), Key: "c", Do: func() { env.Copy(clean(l.GetOutput())) }},
					}
				},
			})
		}),
	)
})

// lineEnd describes a line's result.
func lineEnd(l *linesv1.Line) (string, style.Tone) {
	switch {
	case l.GetStopped():
		return kit.T("Stopped"), style.Warning
	case l.GetError() != "":
		return clean(l.GetError()), style.Danger
	case l.GetCode() == 124:
		return kit.T("Timed out"), style.Danger
	case l.GetCode() == 126:
		return kit.T("Refused"), style.Danger
	case l.GetCode() == 127:
		return kit.T("Could not start"), style.Danger
	case l.GetCode() != 0:
		return kit.T("Exit code %d", l.GetCode()), style.Danger
	}
	return kit.T("Done"), style.Success
}

// linePage shows a completed line and its output.
var linePage = component.New(func(c *state.Ctx, l *linesv1.Line) element.Node {
	words, tone := lineEnd(l)
	cut := ""
	if l.GetCut() {
		cut = kit.T("Only the end of the output was kept.")
	}
	return kit.Body(kit.BodyProps{},
		kit.Facts(
			kit.Fact{Label: kit.T("Command"), Value: clean(l.GetCommand())},
			kit.Fact{Label: kit.T("Folder"), Value: clean(l.GetFolder())},
			kit.Fact{Label: kit.T("When"), Value: kit.When(at(l.GetTime()))},
			kit.Fact{Label: kit.T("Result"), Value: words, Tone: tone},
			kit.Fact{Label: kit.T("Output"), Value: cut, Tone: style.Warning},
		),
		output(kit.T("Output"), l.GetOutput()),
	)
})

// runLine runs a command line and writes its output to a log. It returns the line's record, and an error when the command did not
// succeed.
func runLine(ctx context.Context, client linesv1connect.LineServiceClient, r lineRun, profile string, log *kit.Log) (*linesv1.Line, error) {
	request := &linesv1.RunRequest{SessionId: r.session, Line: r.line, Folder: r.folder, Shell: r.shell}
	if r.session != "" {
		request.Profile = profile
	}
	started := timestamppb.Now()
	stream, err := client.Run(ctx, request)
	if err != nil {
		return nil, err
	}
	var ended *linesv1.Line
	var all strings.Builder
	out := &lineWriter{log: log}
	err = kit.Each(stream, func(e *linesv1.RunEvent) {
		switch kind := e.GetKind().(type) {
		case *linesv1.RunEvent_Output:
			all.WriteString(kind.Output)
			out.write(kind.Output)
		case *linesv1.RunEvent_Done:
			ended = kind.Done
		}
	})
	out.close()
	switch {
	case ended == nil && ctx.Err() != nil:
		// The server does not send a record for a line that was stopped here.
		return &linesv1.Line{Time: started, Command: r.line, Folder: r.folder, Output: all.String(), Stopped: true, Code: 130}, ctx.Err()
	case err != nil:
		return nil, err
	case ended == nil:
		return nil, errors.New(kit.T("The connection ended before the command finished."))
	}
	switch words, _ := lineEnd(ended); {
	case ended.GetError() != "":
		return ended, errors.New(clean(ended.GetError()))
	case ended.GetCode() != 0 || ended.GetStopped():
		return ended, errors.New(words + ".")
	}
	if all.Len() == 0 {
		log.Quiet(kit.T("The command did not write any output."))
	}
	return ended, nil
}
