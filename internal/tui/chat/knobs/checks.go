package knobs

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// checksView checks the fallback models, reads the file with the keys again, and shows the battery of the server's computer.
var checksView = component.View(func(c *state.Ctx) element.Node {
	f, words := useFacts(c), link.Words(c)
	found, find := state.UseState[*agentv1.CheckFallbacksResponse](c, nil)
	env, loaded := state.UseState[*agentv1.ReloadEnvResponse](c, nil)
	check := link.Do(c, link.Act[bool]{Name: "Check the fallback models", Inline: true,
		Ask: func(live bool) *link.Question {
			if !live {
				return nil
			}
			return &link.Question{Title: "Ask every fallback model for an answer?", Text: "Each one that is ready gets a short request, which its provider may charge for.", Yes: "Ask them"}
		},
		Call: func(ctx context.Context, conn link.Conn, live bool) (link.Outcome, error) {
			got, err := agentv1connect.NewAgentServiceClient(conn).CheckFallbacks(ctx, &agentv1.CheckFallbacksRequest{Profile: f.profile, Live: live, RequestId: rand.Text()})
			if err == nil {
				find(got)
			}
			return link.Outcome{}, err
		}})
	reload := link.Do(c, link.Act[struct{}]{Name: "Read the .env file again", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		got, err := agentv1connect.NewAgentServiceClient(conn).ReloadEnv(ctx, &agentv1.ReloadEnvRequest{Profile: f.profile, SessionId: f.chat.ID, RequestId: rand.Text()})
		if err == nil {
			loaded(got)
		}
		return link.Outcome{}, err
	}})
	battery := link.Load(c, func(ctx context.Context, conn link.Conn) (*agentv1.BatteryResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Battery(ctx, &agentv1.BatteryRequest{})
	})

	plain, live, again := ui.Do("Check", "c", check, false), ui.Do("Ask each for an answer", "l", check, true), ui.Do("Read it again", "r", reload, struct{}{})
	ui.UseCommands(c, plain, live, again)
	first := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return first.Current })

	fallbacks := []element.Node{ui.Heading("Fallback models"), ui.Quiet("They answer in turn when the main model fails.", ui.Prose), ui.Buttons(false, plain, live), ui.Outcome(check)}
	if found != nil {
		fallbacks = append(fallbacks, verdicts(found))
	}
	file := []element.Node{ui.Heading("Keys in the .env file"), ui.Quiet("Commands and tools of this conversation see the variables it sets.", ui.Prose), element.FragmentWithRef(first, ui.Buttons(false, again)), ui.Outcome(reload)}
	if env != nil {
		facts := []ui.Fact{{Label: "File", Value: env.GetPath()}, {Label: "Sets", Value: words.N(len(env.GetNames()), "%d variable", "%d variables", len(env.GetNames())), Notes: env.GetNames()}}
		if env.GetUpdated() > 0 {
			facts = append(facts, ui.Fact{Label: "Changed", Value: words.N(env.GetUpdated(), "%d variable", "%d variables", env.GetUpdated())})
		}
		file = append(file, ui.Sheet(facts...))
	}
	var power element.Node
	if at, has := battery.Value(); has && at.GetAvailable() || battery.Err() != nil {
		power = component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("Battery of the server's computer"),
			ui.Show(battery, func(b *agentv1.BatteryResponse) element.Node { return charge(b, words.Span) }))
	}
	if battery.Err() == nil {
		power = element.Fragment(power, landing(landingProps{func() ui.Target { return first.Current }}))
	}
	return component.ScrollView(component.ScrollViewProps{Label: "Checks", Style: ui.Fill}, component.Col(component.Props{Gap: 2, FlexShrink: style.Off},
		component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, file...), power, component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, fallbacks...)))
})

type landingProps struct{ on func() ui.Target }

// landing gives the keyboard to the page's first button when what had it is gone, such as the button that read the battery again.
var landing = component.New(func(c *state.Ctx, p landingProps) element.Node {
	ui.UseArrival(c, p.on)
	return nil
})

// verdicts lists how each fallback model stands, in the order they are tried.
func verdicts(found *agentv1.CheckFallbacksResponse) element.Node {
	var facts []ui.Fact
	for i, r := range found.GetResults() {
		one := ui.Fact{Label: fmt.Sprintf("%d. %s", i+1, r.GetModel()), Value: stands(r) + " on " + r.GetProvider(), State: ui.Good}
		if !r.GetReady() {
			one.State, one.Notes = ui.Failed, []string{r.GetError()}
		}
		if r.LatencyMs != nil {
			took := "Answered after "
			if !r.GetReady() {
				took = "Failed after "
			}
			one.Notes = append(one.Notes, took+(time.Duration(r.GetLatencyMs())*time.Millisecond).String())
		}
		if r.GetModelReturned() != "" && r.GetModelReturned() != r.GetModel() {
			one.Notes = append(one.Notes, "The provider says "+r.GetModelReturned()+" answered.")
		}
		// The server names the kind of credential and then the account.
		if _, from, _ := strings.Cut(r.GetAuthSource(), " "); from != "" {
			one.Notes = append(one.Notes, "Account "+from)
		}
		one.Notes = slices.DeleteFunc(one.Notes, func(s string) bool { return s == "" })
		facts = append(facts, one)
	}
	for _, dropped := range found.GetDropped() {
		facts = append(facts, ui.Fact{Label: "Left out", Value: dropped, State: ui.Attention})
	}
	if len(facts) == 0 {
		return ui.Status(ui.Off, "The profile names no fallback model, so a failure of the main model ends the reply.")
	}
	return ui.Sheet(facts...)
}

// stands says in a word or two how a fallback model stands. The server's own sentence follows for one that is not ready.
func stands(r *agentv1.FallbackCheck) string {
	switch {
	case r.GetReady() && r.Answered != nil:
		return "Answers"
	case r.GetReady():
		return "Ready"
	case !r.GetConfigured():
		return "Not set up"
	case !r.GetAuthReady():
		return "Not signed in"
	}
	return "Gives no answer"
}

// charge describes the battery.
func charge(b *agentv1.BatteryResponse, span func(time.Duration) string) element.Node {
	state := map[string]ui.State{"good": ui.Good, "warn": ui.Attention, "bad": ui.Failed, "critical": ui.Failed}[b.GetCategory()]
	said := fmt.Sprintf("%d%%", b.GetPercent())
	switch {
	case b.GetCharging():
		said += ", charging"
	case b.GetPlugged():
		said += ", on external power"
	case b.GetSecondsLeft() > 0:
		said += ", about " + span(time.Duration(b.GetSecondsLeft())*time.Second) + " left"
	default:
		said += ", on battery"
	}
	if b.GetSaver() {
		said += ", saving power"
	}
	return ui.Status(state, said)
}
