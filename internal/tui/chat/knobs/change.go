package knobs

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// reach says how far a choice goes.
type reach string

const (
	here    reach = "session" // This conversation.
	once    reach = "once"    // The next reply alone.
	global  reach = "global"  // This conversation and new ones.
	always  reach = "model"   // Every conversation on the model in force.
	profile reach = "profile" // New conversations.
)

// pick is a choice on its way to the server.
type pick struct {
	knob     knob
	id       string // The session, set once there is one.
	profile  string
	provider string // The provider of a model, or the one an account belongs to.
	value    string // What was chosen. Clear takes the choice back.
	clear    bool
	reach    reach
	token    string // Confirms a model the server warned about.
	lasting  bool   // The server stops asking about the model.
	ask      string // What to confirm first, the server's words for what the choice does. Empty asks nothing.
}

// changer changes what holds for the conversation.
type changer struct {
	set    link.Doing[pick, struct{}]
	guard  link.Doing[pick, struct{}]
	warned *warning
	facts  facts
	warn   func(*warning)
	link   link.Doing[struct{}, struct{}] // Connects a provider.
}

// warning is what the server says about a model before it is used.
type warning struct {
	pick   pick
	answer *providerv1.GuardResponse
}

// useChanger is a hook that gives a component the ways to change the conversation. done runs once a choice holds. What the server says about
// it is a notice when tells is set, and otherwise the component shows it.
func useChanger(c *state.Ctx, f facts, tells bool, done func()) changer {
	l := state.Use(c, link.Current)
	warned, warn := state.UseState[*warning](c, nil)
	set := link.Task(c, link.Job[pick, struct{}]{Name: "Change this conversation", Inline: true,
		Ask: func(p pick) *link.Question {
			if p.ask == "" {
				return nil
			}
			return &link.Question{Title: "Let the agent do more without asking?", Text: p.ask + ".", Yes: "Allow it", Danger: true}
		},
		Run: func(ctx context.Context, w *icebath.Client, p pick, _ func(struct{})) (link.Outcome, error) {
			said, err := p.send(ctx, w)
			return link.Did(said), err
		},
		Done: func(_ pick, out link.Outcome) {
			warn(nil)
			f.refresh()
			if tells && out.Said != "" {
				l.Tell(link.Notice{ID: told, Tone: link.Note, Title: "This conversation", Body: out.Said})
			}
			done()
		}})
	guard := link.Do(c, link.Act[pick]{Name: "Check the model", Inline: true, Call: func(ctx context.Context, conn link.Conn, p pick) (link.Outcome, error) {
		answer, err := providerv1connect.NewProviderServiceClient(conn).Guard(ctx, &providerv1.GuardRequest{Provider: p.provider, Model: p.value,
			Profile: p.profile, Held: f.knobs.GetHeld(), From: f.knobs.GetModel()})
		switch {
		case err != nil:
			return link.Outcome{}, err
		case answer.GetNever():
			return link.Judge(false, answer.GetText(), "Pick another model."), nil
		case len(answer.GetWarnings()) > 0:
			warn(&warning{p, answer})
		default:
			f.start(set, p)
		}
		return link.Outcome{}, nil
	}})
	nav, sheet := state.Use(c, shell.Current), state.UseRef(c, false)
	connect := link.Do(c, link.Act[struct{}]{Name: "Connect a provider",
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			listed, err := providerv1connect.NewProviderServiceClient(conn).List(ctx, &providerv1.ListRequest{Profile: f.profile})
			if err != nil || slices.ContainsFunc(listed.GetProviders(), func(p *providerv1.Provider) bool { return p.GetReady() && !p.GetDisabled() }) {
				return link.Outcome{}, err
			}
			sheet.Current = true
			return link.Outcome{Tone: link.Broke, Said: cmp.Or(f.knobs.GetUnready(), "No provider is connected."), Need: link.NeedModel}, nil
		},
		Done: func(struct{}, link.Outcome) {
			if sheet.Current { // The person came here by the window's sheet, which connected one.
				sheet.Current = false
				f.refresh()
				return
			}
			nav.Open("providers", "")
		}})
	return changer{set, guard, warned, f, warn, connect}
}

// start runs the change on the conversation's session, which starts first when there is none.
func (f facts) start(set link.Doing[pick, struct{}], p pick) {
	p.profile = f.profile
	if p.reach == profile {
		set.Run(p)
		return
	}
	f.chat.Begin(func(id string) {
		p.id = id
		set.Run(p)
	})
}

// run makes the choice. A model goes past the server's guards first.
func (ch changer) run(p pick) {
	ch.clear()
	p.profile = ch.facts.profile
	if p.knob == model && !p.clear && p.provider != "" {
		ch.guard.Run(p)
		return
	}
	ch.facts.start(ch.set, p)
}

// confirm uses the model the server warned about, and has the server stop asking about it when lasting is set.
func (ch changer) confirm(lasting bool) {
	p := ch.warned.pick
	p.token, p.lasting = ch.warned.answer.GetToken(), lasting
	ch.facts.start(ch.set, p)
}

// clear forgets how the last change went.
func (ch changer) clear() {
	ch.set.Clear()
	ch.guard.Clear()
	ch.warn(nil)
}

func (ch changer) pending() bool { return ch.set.Pending() || ch.guard.Pending() }

// trouble returns what went wrong with the last change, and false while nothing did.
func (ch changer) trouble() (link.Outcome, bool) {
	for _, d := range []link.Doing[pick, struct{}]{ch.set, ch.guard} {
		if out, over := d.Outcome(); over && (!out.OK() || out.Tone == link.Warned) {
			return out, true
		}
	}
	return link.Outcome{}, false
}

// send makes the change and returns what the server said about it.
func (p pick) send(ctx context.Context, w *icebath.Client) (string, error) {
	agent := agentv1connect.NewAgentServiceClient(link.ConnOf(ctx, w))
	if p.reach == profile {
		saved, err := configv1connect.NewConfigServiceClient(link.ConnOf(ctx, w)).Set(ctx, &configv1.SetRequest{Key: keys[p.knob], Profile: p.profile, Value: quoted(p.value)})
		return cmp.Or(saved.GetNote(), "New conversations start with it."), err
	}
	switch p.knob {
	case model:
		if p.lasting {
			if _, err := providerv1connect.NewProviderServiceClient(link.ConnOf(ctx, w)).Allow(ctx, &providerv1.AllowRequest{Provider: p.provider, Model: p.value, Profile: p.profile}); err != nil {
				return "", err
			}
		}
		done, err := agent.SetModel(ctx, &agentv1.SetModelRequest{SessionId: p.id, Profile: p.profile, Provider: p.provider, Model: p.value, Clear: p.clear,
			Reach: string(p.reach), Confirm: p.token})
		return done.GetSaid(), err
	case effort:
		done, err := agent.SetEffort(ctx, &agentv1.SetEffortRequest{SessionId: p.id, Profile: p.profile, Effort: p.value, Clear: p.clear, ForModel: p.reach == always})
		return done.GetSaid(), err
	case speed:
		done, err := agent.SetSpeed(ctx, &agentv1.SetSpeedRequest{SessionId: p.id, Profile: p.profile, Speed: p.value, Clear: p.clear, Global: p.reach == global})
		return done.GetSaid(), err
	case mixture:
		done, err := agent.SetMixture(ctx, &agentv1.SetMixtureRequest{SessionId: p.id, Profile: p.profile, Mixture: p.value, Clear: p.clear})
		return done.GetSaid(), err
	case busy:
		done, err := agent.SetBusy(ctx, &agentv1.SetBusyRequest{SessionId: p.id, Profile: p.profile, Mode: p.value, Clear: p.clear})
		return done.GetSaid(), err
	case account, limit:
		request := &agentv1.SetAccountRequest{SessionId: p.id, Profile: p.profile, Provider: p.provider, Clear: p.clear, RequestId: rand.Text()}
		if p.knob == account {
			request.Account = p.value
		} else {
			request.OnExhausted = p.value
		}
		done, err := agent.SetAccount(ctx, request)
		return strings.TrimSpace(done.GetSaid() + " " + done.GetWarning()), err
	case edits:
		kept, err := read(ctx, link.ConnOf(ctx, w), p.profile, p.id)
		if err != nil {
			return "", err
		}
		done, err := w.SetEdits(ctx, kept.session, &agentv1.SetEditsRequest{Profile: link.In(ctx, p.profile), Policy: p.value, Clear: p.clear, RequestId: rand.Text()})
		return done.GetSaid(), err
	case approvals:
		done, err := approvalsv1connect.NewApprovalsServiceClient(link.ConnOf(ctx, w)).Skip(ctx, &approvalsv1.SkipRequest{Session: p.id, Profile: p.profile, Mode: p.value})
		return done.GetNote(), err
	case personality:
		done, err := agent.Command(ctx, &agentv1.CommandRequest{SessionId: p.id, Profile: p.profile, Line: "/personality " + cmp.Or(p.value, "none"),
			Surface: icebath.KindTUI, RequestId: rand.Text()})
		if err == nil && done.GetOutcome() != "ran" {
			err = errors.New(done.GetOutput())
		}
		return done.GetOutput(), err
	}
	return "", errors.New("There is no control for " + string(p.knob) + ".")
}

// quoted returns text as the single-line YAML the settings take.
func quoted(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// widens reports whether a choice lets the agent do more without asking than what holds now. The server lists the modes strictest first.
func widens(from, to string, strictest []string) bool {
	was, next := slices.Index(strictest, from), slices.Index(strictest, to)
	return was >= 0 && next > was
}
