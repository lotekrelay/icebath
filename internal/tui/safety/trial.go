package safety

import (
	"context"
	"strings"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// trial says whether the dialog that tries a command is open, and with which command.
type trial struct {
	open    bool
	command string
}

type tryProps struct {
	start string
	now   standing
	close func()
	done  func()
}

// verdicts are the server's verdicts about a command, as TestResponse names them.
var verdicts = map[string]struct {
	state ui.State
	words string
}{
	"allow":         {ui.Good, "Runs without asking you"},
	"ask-approval":  {ui.Attention, "Asks you first"},
	"hardline-deny": {ui.Failed, "Never runs"},
	"user-deny":     {ui.Failed, "Never runs, because you blocked it"},
}

// tryout asks the server what would happen to a command. The command never runs.
var tryout = component.New(func(c *state.Ctx, p tryProps) element.Node {
	text, write := state.UseState(c, p.start)
	asked, ask := state.UseState(c, strings.TrimSpace(p.start))
	verdict := link.Load(c, func(ctx context.Context, conn link.Conn) (*approvalsv1.TestResponse, error) {
		if asked == "" {
			return nil, nil
		}
		return approvalsv1connect.NewApprovalsServiceClient(conn).Test(ctx, &approvalsv1.TestRequest{Command: asked})
	}, asked)
	gate := useGate(c, p.now, true, func() { verdict.Reload(); p.done() })
	send := ui.Can("See what happens to it", "", func() { ask(strings.TrimSpace(text)) })
	send.Disabled = strings.TrimSpace(text) == ""
	var answer element.Node
	if asked != "" {
		answer = ui.Show(verdict, func(v *approvalsv1.TestResponse) element.Node {
			if v == nil {
				return nil
			}
			is, known := verdicts[v.GetVerdict()]
			if !known {
				is.state, is.words = ui.Attention, v.GetVerdict()
			}
			facts := []ui.Fact{{Label: "Would run on", Value: v.GetBackendTitle()}}
			if v.GetIsolated() {
				facts[0].Notes = []string{"A sandbox of its own."}
			}
			if v.GetRule() != "" {
				facts = append(facts, ui.Fact{Label: "Rule", Value: plain(v.GetRule())})
			}
			var commands []ui.Command
			if v.GetVerdict() == "ask-approval" {
				commands = append(commands, ui.Do("Let exactly this run", "", gate.allow, v.GetCommand()))
			}
			if known && is.state != ui.Failed {
				commands = append(commands, ui.Do("Never run it", "", gate.block, block{to: v.GetCommand()}))
			}
			return detail(code(v.GetCommand()), ui.Status(is.state, is.words), component.Text(plain(v.GetDetail()), ui.Prose), ui.Sheet(facts...), ui.Buttons(false, commands...))
		})
	}
	return window("Try a command", 88, p.close,
		component.Input(component.InputProps{Label: "Command", AutoFocus: true, Hint: "It does not run. The server says what would happen to it.", Placeholder: "rm -rf build",
			Value: state.Bind(text, write), OnSubmit: func(string) { send.Run() }}),
		ui.Buttons(false, send),
		component.ScrollView(component.ScrollViewProps{Label: "What happens to it", MinHeight: 0}, answer), ui.Outcome(gate.allow), ui.Outcome(gate.block))
})
