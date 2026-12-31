package connection

import (
	"context"
	"slices"
	"strings"

	shellpathv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1/shellpathv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// pathStates translate the server's words for how a check went.
var pathStates = map[string]ui.State{"good": ui.Good, "warn": ui.Attention, "bad": ui.Failed}

// pathPart shows how shells on the server's computer find icebath, and repairs it.
var pathPart = component.View(func(c *state.Ctx) element.Node {
	here := state.Use(c, state.Use(c, link.Current).Server())
	report := link.Load(c, func(ctx context.Context, conn link.Conn) (*shellpathv1.ReportResponse, error) {
		return shellpathv1connect.NewShellPathServiceClient(conn).Report(ctx, &shellpathv1.ReportRequest{})
	})
	// What a repair works on is the files it may write, one per line.
	repair := link.Do(c, link.Act[string]{Name: "Set up the shell path", Inline: true, Done: func(string, link.Outcome) { report.Reload() },
		Ask: func(files string) *link.Question {
			return &link.Question{Title: "Set up the shell path?", Text: "The server writes only these files, on the computer it runs on:\n- " + strings.ReplaceAll(files, "\n", "\n- "), Yes: "Write them"}
		},
		Call: func(ctx context.Context, conn link.Conn, files string) (link.Outcome, error) {
			done, err := shellpathv1connect.NewShellPathServiceClient(conn).SetUp(ctx, &shellpathv1.SetUpRequest{Files: strings.Split(files, "\n")})
			out := link.Outcome{Next: done.GetRunning()}
			var said []string
			for _, line := range done.GetLines() {
				said = append(said, line.GetText())
				switch line.GetState() {
				case "bad":
					out.Tone = link.Broke
				case "warn":
					out.Tone = max(out.Tone, link.Warned)
				}
			}
			out.Said = strings.Join(said, "\n")
			return out, err
		}})
	return ui.Show(report, func(r *shellpathv1.ReportResponse) element.Node {
		commands := []ui.Command{ui.Can("Look again", "l", report.Reload)}
		if files := repairs(r.GetItems()); files != "" {
			commands = append([]ui.Command{ui.Do("Repair everything", "shift+r", repair, files)}, commands...)
		}
		var notes []element.Node
		if !r.GetHere() {
			notes = append(notes, ui.Quiet("These are the shells of the computer that runs the server at "+here.Name()+".", ui.Prose))
		}
		if r.GetSettling() != "" {
			notes = append(notes, ui.Status(ui.Working, r.GetSettling()))
		}
		if r.GetRunning() != "" {
			notes = append(notes, ui.Status(ui.Attention, r.GetRunning()))
		}
		var above element.Node
		if len(notes) > 0 {
			above = component.Col(component.Props{FlexShrink: style.Off}, notes...)
		}
		return ui.Page([]element.Node{ui.Buttons(false, commands...)}, above, ui.Outcome(repair), ui.Browse(ui.Browser[*shellpathv1.Item]{
			Label: "Checks", Items: r.GetItems(), Page: commands,
			Key: (*shellpathv1.Item).GetKey, Group: (*shellpathv1.Item).GetGroup,
			Row: func(i *shellpathv1.Item) ui.Row {
				return ui.Row{State: pathStates[i.GetState()], Name: visible(i.GetTitle()), About: visible(i.GetValue())}
			},
			Detail: func(i *shellpathv1.Item) element.Node { return pathDetail(i) },
			Commands: func(i *shellpathv1.Item) []ui.Command {
				if !i.GetRepairs() {
					return nil
				}
				return []ui.Command{ui.Do("Repair", "p", repair, repairs([]*shellpathv1.Item{i}))}
			},
			Empty: ui.Empty("Nothing to check", "The server found nothing about its shells to report.", ui.Can("Look again", "l", report.Reload))}))
	})
})

// repairs lists the files a repair of items writes, each once.
func repairs(items []*shellpathv1.Item) string {
	var files []string
	for _, item := range items {
		for _, file := range item.GetFiles() {
			if item.GetRepairs() && !slices.Contains(files, file) {
				files = append(files, file)
			}
		}
	}
	return strings.Join(files, "\n")
}

func pathDetail(i *shellpathv1.Item) element.Node {
	parts := []element.Node{component.Text(visible(i.GetValue()), ui.Prose), component.Text(visible(i.GetDetail()), ui.Prose)}
	if i.GetFix() != "" {
		parts = append(parts, group("What to do", component.Text(visible(i.GetFix()), ui.Prose)))
	}
	if i.GetRepairs() {
		files := make([]element.Node, len(i.GetFiles()))
		for n, file := range i.GetFiles() {
			files[n] = component.Text(visible(file))
		}
		parts = append(parts, group("A repair writes", files...))
	}
	if i.GetProfile() != "" {
		parts = append(parts, ui.Quiet("About profile "+i.GetProfile()+"."))
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}
