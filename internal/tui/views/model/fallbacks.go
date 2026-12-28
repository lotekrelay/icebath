package model

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// liveCheck is a fallback check that sends a request to each model.
type liveCheck struct {
	running bool
	chain   string // The checked models, in the form returned by chainOf
	answer  *agentv1.CheckFallbacksResponse
}

// fallback is a model that takes over when the previous one fails, together with its check result.
type fallback struct {
	index int
	entry string
	check *agentv1.FallbackCheck // Nil when the server skips the entry
}

// chain returns the fallback models exactly as they are written in the settings.
func (s *settings) chain() []string {
	if s == nil {
		return nil
	}
	value, err := icebath.DecodeValue(s.found[keyFallbacks].GetValue())
	if err != nil {
		return nil
	}
	list, _ := value.([]any)
	var out []string
	for _, item := range list {
		if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
			out = append(out, text)
		}
	}
	return out
}

// chainOf joins fallback models into one string for comparing lists.
func chainOf(entries []string) string {
	return strings.Join(entries, "\n")
}

// fallbacksTab lists the models that take over in turn when the main model fails, and shows whether they are ready.
var fallbacksTab = component.New(func(c *state.Ctx, props partProps) element.Node {
	s, b := props.sight, props.board
	env, entries := s.env, s.set.chain()
	live := state.Use(c, b.live)
	checked := kit.UseQuery(c, func(ctx context.Context) (*agentv1.CheckFallbacksResponse, error) {
		return agent(env).CheckFallbacks(ctx, &agentv1.CheckFallbacksRequest{RequestId: uuid.NewString()})
	})
	useReload(c, checked.Reload, chainOf(entries))
	answer := checked.Value
	if live.answer != nil && live.chain == chainOf(entries) {
		answer = live.answer
	}

	write := func(ctx context.Context, next []string) error {
		_, err := save(ctx, env, icebath.SettingValue{Key: keyFallbacks, Value: next})
		return err
	}
	check := kit.Action{
		Label: kit.T("Test each model"), Key: "l", Disabled: len(entries) == 0 || live.running,
		Confirm: kit.T("Send one short request to every fallback model that is set up? The providers may charge for it."),
		Run: func(ctx context.Context) error {
			b.live.Set(liveCheck{running: true})
			answer, err := agent(env).CheckFallbacks(ctx, &agentv1.CheckFallbacksRequest{Live: true, RequestId: uuid.NewString()})
			b.live.Set(liveCheck{chain: chainOf(entries), answer: answer})
			return err
		},
	}
	ask := state.UseRef(c, b.aim.live)
	state.UseEffect(c, func() state.Cleanup {
		// The user typed /fallbacks --live, so the question opens once the models are known.
		if ask.Current && len(entries) > 0 {
			ask.Current = false
			env.Run(check)
		}
		return nil
	}, state.On(len(entries)))

	actions := []kit.Action{
		{Label: kit.T("Add a model"), Key: "a", Primary: true, Do: func() {
			env.PickOption(kit.OptionPick{
				Title: kit.T("Add a fallback model"), Picks: "model", Key: keyFallbacks,
				Pick: func(ctx context.Context, o *configv1.Option) error {
					return write(ctx, append(slices.Clone(entries), o.GetValue()))
				},
			})
		}},
		check,
		{Label: kit.T("Check again"), Key: "r", Do: func() {
			b.live.Set(liveCheck{})
			checked.Reload()
		}},
	}
	var status element.Node
	switch {
	case live.running:
		status = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Waiting for answers")}})
	case len(answer.GetDropped()) > 0:
		status = kit.Banner(style.Warning, strings.Join(answer.GetDropped(), " "))
	case len(entries) > 0 && answer.GetReady() && answer.GetLive():
		status = kit.Banner(style.Success, kit.T("Every fallback model answered."))
	case len(entries) > 0 && answer.GetReady():
		status = kit.Banner(style.Success, kit.T("Every fallback model is set up."))
	case len(entries) > 0 && answer != nil:
		status = kit.Banner(style.Warning, kit.T("Some fallback models cannot take over. Select a model and press Enter to see why."))
	}
	return kit.Body(kit.BodyProps{
		Plain: true, Actions: actions,
		About: kit.T("When the model fails, these models take over in this order. Changes apply to new sessions."),
	}, failure(s.failed), failure(checked.Err), status, landed(len(entries) > 0, fallbackTable(fallbackProps{
		env: env, items: fallbacks(entries, answer), write: func(ctx context.Context, next []string) error {
			return write(ctx, next)
		},
	})))
})

// fallbacks combines the models from the settings with their check results.
func fallbacks(entries []string, answer *agentv1.CheckFallbacksResponse) []fallback {
	results := slices.Clone(answer.GetResults())
	out := make([]fallback, len(entries))
	for i, entry := range entries {
		out[i] = fallback{index: i, entry: entry}
		// The results are in the same order as the entries, but leave out the entries that the server skips.
		if at := slices.IndexFunc(results, func(r *agentv1.FallbackCheck) bool { return r.GetEntry() == strings.TrimSpace(entry) }); at >= 0 {
			out[i].check = results[at]
			results = slices.Delete(results, at, at+1)
		}
	}
	return out
}

// fallbackProps are the props of fallbackTable.
type fallbackProps struct {
	env   *kit.Env
	items []fallback
	write func(ctx context.Context, next []string) error
}

// fallbackTable shows the fallback models in a table.
var fallbackTable = component.New(func(c *state.Ctx, props fallbackProps) element.Node {
	selected, choose := state.UseState(c, "")
	entries := make([]string, len(props.items))
	for i, f := range props.items {
		entries[i] = f.entry
	}
	// move changes a model's position and keeps it selected.
	move := func(from, to int) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			next := slices.Clone(entries)
			next[from], next[to] = next[to], next[from]
			if err := props.write(ctx, next); err != nil {
				return err
			}
			choose(strconv.Itoa(to))
			return nil
		}
	}
	return kit.Table(kit.TableProps[fallback]{
		Label: kit.T("Fallback models"), Items: props.items, NoSort: true, Selected: state.Bind(selected, choose),
		Key:   func(f fallback) string { return strconv.Itoa(f.index) },
		Empty: kit.T("There are no fallback models. If the model fails, the reply fails too."),
		Columns: []kit.Column[fallback]{
			{Title: kit.T("Order"), Width: 5, Align: style.End, Text: func(f fallback) string { return strconv.Itoa(f.index + 1) }},
			{Title: kit.T("Model"), Width: style.Fr(2), Text: func(f fallback) string { return f.entry }},
			{Title: kit.T("State"), Width: 14, Text: func(f fallback) string { said, _ := f.standing(); return said },
				Tone: func(f fallback) style.Tone { _, tone := f.standing(); return tone }},
			{Title: kit.T("About"), Width: style.Fr(2), Quiet: true, Text: func(f fallback) string {
				if f.check != nil && f.check.LatencyMs != nil {
					return kit.T("Answered in %s", took(f.check))
				}
				return kit.Or(f.check.GetError(), credential(f.check))
			}},
		},
		OnOpen: func(f fallback) { props.env.Show(f.entry, fallbackDetail(f)) },
		Actions: func(f fallback) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Details"), Key: "i", Do: func() { props.env.Show(f.entry, fallbackDetail(f)) }},
				{Label: kit.T("Move up"), Key: "u", Disabled: f.index == 0, Run: move(f.index, f.index-1)},
				{Label: kit.T("Move down"), Key: "j", Disabled: f.index == len(entries)-1, Run: move(f.index, f.index+1)},
				{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
					Confirm: kit.T("Remove %s from the fallback models? New sessions will not use it when a model fails.", f.entry),
					Run: func(ctx context.Context) error {
						return props.write(ctx, slices.Delete(slices.Clone(entries), f.index, f.index+1))
					}},
			}
		},
	})
})

// standing returns the fallback model's status and tone.
func (f fallback) standing() (string, style.Tone) {
	switch {
	case f.check == nil:
		return kit.T("Skipped"), style.Warning
	case f.check.GetReady() && f.check.Answered != nil:
		return kit.T("Answered"), style.Success
	case f.check.GetReady():
		return kit.T("Set up"), style.Success
	case !f.check.GetConfigured():
		return kit.T("Not found"), style.Danger
	case !f.check.GetAuthReady():
		return kit.T("Not connected"), style.Danger
	}
	return kit.T("No answer"), style.Danger
}

// credential describes where a fallback model gets its key.
func credential(r *agentv1.FallbackCheck) string {
	if r.GetAuthSource() == "none" {
		return kit.T("No key needed")
	}
	return r.GetAuthSource()
}

// took returns a fallback model's response time.
func took(r *agentv1.FallbackCheck) string {
	return kit.Span(time.Duration(r.GetLatencyMs()) * time.Millisecond)
}

// fallbackDetail shows a fallback model's check result.
func fallbackDetail(f fallback) element.Node {
	r := f.check
	if r == nil {
		return component.Text(kit.T("This entry is skipped because it is not in the form provider:model."))
	}
	said, tone := f.standing()
	answered := ""
	if r.LatencyMs != nil {
		answered = took(r)
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
		kit.Fact{Label: kit.T("Problem"), Value: r.GetError(), Tone: style.Danger},
		kit.Fact{Label: kit.T("Provider"), Value: r.GetProvider()},
		kit.Fact{Label: kit.T("Model"), Value: r.GetModel()},
		kit.Fact{Label: kit.T("Address"), Value: r.GetBaseUrl()},
		kit.Fact{Label: kit.T("Request format"), Value: r.GetMode()},
		kit.Fact{Label: kit.T("Credential"), Value: credential(r)},
		kit.Fact{Label: kit.T("Answered in"), Value: answered},
		kit.Fact{Label: kit.T("Model that answered"), Value: r.GetModelReturned()},
	)
}
