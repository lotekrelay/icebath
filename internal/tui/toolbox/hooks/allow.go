package hooks

import (
	"context"
	"errors"
	"strings"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type allowProps struct {
	all   []entry // What is allowed.
	by    map[string]*hooksv1.Point
	every bool // It is everything that waits.
	shut  func()
}

// names is everything that is allowed as text, which changes when anything of it does.
func names(by map[string]*hooksv1.Point, all []entry) string {
	var text strings.Builder
	text.WriteString("hooks\n")
	for _, e := range all {
		text.WriteString(e.key() + "\n" + e.hook.GetCommand() + "\n" + e.name() + "\n" + strings.Join(e.events(), ",") + "\n" + e.hook.GetMatcher() + "\n" + e.folder.GetCommand() + "\n" + e.folder.GetPath() + "\n" + e.folder.GetDescription() + "\n" + e.hook.GetState() + e.folder.GetState() + "\n" + when(by, e) + "\n")
	}
	return text.String()
}

// allowing shows everything that is about to be allowed, hook folders too, and allows it once the person saw all of it. The list follows the
// server, and one that changes has to be read again.
var allowing = component.New(func(c *state.Ctx, p allowProps) element.Node {
	about := names(p.by, p.all)
	latest := state.UseRef(c, about)
	state.UseLayoutEffect(c, func() state.Cleanup { latest.Current = about; return nil }, state.On(about))
	allow := link.Do(c, link.Act[string]{Name: "Allow", Inline: true, Done: func(string, link.Outcome) { p.shut() },
		Call: func(ctx context.Context, conn link.Conn, seen string) (link.Outcome, error) {
			if seen != latest.Current {
				return link.Outcome{}, errors.New("What waits changed as you answered. Read it again.")
			}
			client := hooksv1connect.NewHooksServiceClient(conn)
			if p.every {
				done, err := client.Accept(ctx, &hooksv1.AcceptRequest{})
				out := link.Did(kit.Plain(done.GetSaid()))
				if done.GetUnsaved() {
					out.Tone = link.Warned
				}
				return out, err
			}
			if len(p.all) == 0 {
				return link.Outcome{}, errors.New("It is no longer there.")
			}
			t := targetOf(p.all[0])
			if t.kind == "folder" {
				done, err := client.AllowFolder(ctx, &hooksv1.FolderRequest{Name: t.name})
				return changed(done), err
			}
			done, err := client.Allow(ctx, &hooksv1.AllowRequest{Event: t.event, Command: t.name})
			return changed(done), err
		}})
	title, yes := "Let this hook run?", "Allow"
	if p.every {
		title, yes = "Let everything that waits run?", "Allow all of it"
	}
	body := []element.Node{ui.Quiet("These run as programs of yours on the server's computer, by themselves, each time their event happens.", ui.Prose)}
	for _, e := range p.all {
		kind := "Shell hook"
		var facts kit.Facts
		if e.folder != nil {
			kind = "Hook folder " + e.name()
			facts.Add("Folder", e.folder.GetPath())
			facts.Add("What it says it is for", e.folder.GetDescription())
		}
		facts.Add("Runs", when(p.by, e))
		if text := e.hook.GetState() + e.folder.GetState(); text != "" {
			facts.Mark(ui.Attention, "Now", text)
		}
		body = append(body, kit.Section(kind, shell.CommandWhole(e.hook.GetCommand()+e.folder.GetCommand()), ui.Sheet(facts...)))
	}
	if len(p.all) == 0 {
		body = []element.Node{ui.Status(ui.Plain, "Nothing waits to be allowed any more.")}
	}
	commands := []ui.Command{ui.Do(yes, "y", allow, about), ui.Can("Cancel", "n", p.shut)}
	grants := map[string]bool{"y": true}
	if len(p.all) == 0 {
		commands, grants = commands[1:], nil
	}
	return kit.Reading(title, p.shut, component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
		shell.Judge(shell.Judged{About: about, Body: body, Commands: commands, Grants: grants}), ui.Outcome(allow)))
})
