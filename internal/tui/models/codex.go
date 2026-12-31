package models

import (
	"cmp"
	"context"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	codexv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/codexappserver/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/codexappserver/v1/codexappserverv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// codex shows the Codex program: which providers run through it, its own account, and what it has set up.
var codex = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	signing, sign := state.UseState[*signinv1.SignIn](c, nil)
	extras, showExtras := state.UseState(c, []string(nil))
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*codexv1.StatusResponse, error) {
		return codexappserverv1connect.NewCodexAppServiceClient(conn).Status(ctx, &codexv1.StatusRequest{Look: true})
	})
	programs := signin.List(c, "", icebath.SignInProgram)
	out := signin.UseSignOut(c, "", "this program", programs.Reload)
	use := link.Do(c, link.Act[turn]{Name: "Run through Codex", Done: func(turn, link.Outcome) { now.Reload() }, Call: func(ctx context.Context, conn link.Conn, t turn) (link.Outcome, error) {
		done, err := codexappserverv1connect.NewCodexAppServiceClient(conn).Use(ctx, &codexv1.UseRequest{Provider: t.provider, On: t.on})
		return link.Outcome{Said: done.GetNote(), Detail: strings.Join(done.GetLines(), "\n")}, err
	}})
	look := link.Do(c, link.Act[struct{}]{Name: "Plugins and servers", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := codexappserverv1connect.NewCodexAppServiceClient(conn).Extras(ctx, &codexv1.ExtrasRequest{})
		showExtras(done.GetLines())
		if done.GetProblem() != "" {
			return link.Judge(false, done.GetProblem(), ""), err
		}
		return link.Outcome{}, err
	}})
	ask := ui.Do("Show its plugins and servers", "v", look, struct{}{})
	ui.UseCommands(c, ask)
	return signin.Steady("codex", now, func(s *codexv1.StatusResponse) element.Node {
		found := "Not found"
		if s.GetProgram() != "" {
			found = "Found, but it does not run"
		}
		program := ui.Fact{Label: "Program", Value: cmp.Or(s.GetVersion(), found), State: ui.Good}
		if s.GetProgram() != "" {
			program.Notes = append(program.Notes, s.GetProgram())
		}
		if s.GetProblem() != "" {
			program.State, program.Notes = ui.Attention, append(program.Notes, s.GetProblem())
		}
		facts := []ui.Fact{program, {Label: "Signs in with", Value: map[string]string{"icebath": "The provider's account in icebath", "codex": "Its own account"}[s.GetSignIn()]}, {Label: "Folder", Value: s.GetFolder()}}
		for _, l := range s.GetLive() {
			f := ui.Fact{Label: "Runs for a chat", Value: l.GetModel(), State: ui.Plain, Notes: []string{l.GetSession()}}
			if l.GetWorking() {
				f.State = ui.Working
			} else if l.GetServed() != nil {
				f.Notes = append(f.Notes, "Last used "+words.Ago(time.Since(l.GetServed().AsTime())))
			}
			facts = append(facts, f)
		}
		body := []element.Node{component.Text("A provider can run its chats through the Codex program instead of icebath's own agent.", ui.Prose), ui.Sheet(facts...)}
		body = append(body, signin.Steady("programs", programs, func(all []*signinv1.SignIn) element.Node {
			var each []element.Node
			for _, p := range all {
				subject := icebath.SignInSubject{Kind: p.GetSubject().GetKind(), Name: p.GetSubject().GetName()}
				commands := []ui.Command{ui.Can("Sign in", "", func() { sign(p) })}
				if p.GetSignsOut() {
					commands = append(commands, ui.Do("Sign out", "", out, subject))
				}
				each = append(each, component.Col(component.Props{}, ui.Heading(p.GetTitle()+" account"), ui.Sheet(signin.Facts(words, p)...)), ui.Buttons(false, commands...))
			}
			return component.Col(component.Props{Gap: 1, FlexShrink: off}, each...)
		}))
		var each []element.Node
		for _, p := range s.GetProviders() {
			mark, word, label := ui.Off, "icebath's own agent", "Run through Codex"
			if p.GetOn() {
				mark, word, label = ui.Good, "Codex", "Run through icebath"
			}
			each = append(each, component.Row(component.Props{Gap: 2}, component.Text(p.GetTitle(), ui.Line, width(24)), component.Row(component.Props{Gap: 1, Width: 26, FlexShrink: off}, ui.Mark(mark), component.Text(word)),
				ui.Button(ui.Do(label, "", use, turn{named: named{provider: p.GetName()}, on: !p.GetOn()}), false)))
		}
		if len(each) > 0 {
			body = append(body, component.Col(component.Props{}, append([]element.Node{ui.Heading("Providers")}, each...)...))
		}
		body = append(body, ui.Buttons(false, ask), ui.Outcome(look))
		for _, line := range extras {
			body = append(body, component.Text(line, ui.Prose))
		}
		var dialog element.Node
		if signing != nil {
			dialog = signin.Dialog(signin.DialogProps{Title: "Sign in to " + signing.GetTitle(), Close: func() { sign(nil) }, Props: signin.Props{
				Subject: icebath.SignInSubject{Kind: signing.GetSubject().GetKind(), Name: signing.GetSubject().GetName()}, Done: func(*icebath.SignedIn) { programs.Reload(); now.Reload() }}})
		}
		return component.Col(ui.Filling(component.Props{}), scrolled("Codex", body...), dialog)
	})
})
