package safety

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// What a rule does.
const (
	never = "never" // A command that never runs.
	runs  = "runs"  // A command that runs without asking.
	whole = "kind"  // A whole kind of risky command that runs without asking.
)

// rule is a line of the list: what runs without asking, what never runs, or what the server suggests to let run.
type rule struct {
	does     string // never or runs.
	at       int    // The place in its list, counted from 0.
	entry    *approvalsv1.Entry
	proposal *approvalsv1.Proposal
	blocked  string
}

func (r rule) value() string {
	switch {
	case r.entry != nil:
		return r.entry.GetValue()
	case r.proposal != nil:
		return r.proposal.GetPattern()
	}
	return r.blocked
}

func (r rule) key() string {
	switch {
	case r.proposal != nil:
		return "suggested " + r.value()
	case r.entry != nil:
		return "runs " + r.value()
	}
	return fmt.Sprintf("never %d %s", r.at, r.value())
}

// block is a change to the commands that never run. The place is kept beside the text, since a list can hold one twice.
type block struct {
	old   string // The command to change or remove, empty for a new one.
	at    int    // Its place, counted from 1.
	to    string // What it becomes, empty to remove it.
	place int    // The place it gets, counted from 1. 0 adds it at the end.
}

// blockedOf reads the commands that never run from their setting.
func blockedOf(x *configv1.Setting) []string {
	value, _ := icebath.DecodeValue(x.GetValue())
	items, _ := value.([]any)
	all := make([]string, len(items))
	for i, item := range items {
		all[i] = fmt.Sprint(item)
	}
	return all
}

// apply returns the list with the change made. It fails when the list changed since it was shown.
func (b block) apply(list []string) ([]string, error) {
	next := slices.Clone(list)
	if b.old == "" {
		if slices.Contains(next, b.to) {
			return nil, link.Outcome{Tone: link.Broke, Said: b.to + " is blocked already."}
		}
		return append(next, b.to), nil
	}
	if b.at < 1 || b.at > len(next) || next[b.at-1] != b.old {
		return nil, link.Outcome{Tone: link.Broke, Said: "The list of blocked commands changed meanwhile, so nothing was changed. Look at it again."}
	}
	next = slices.Delete(next, b.at-1, b.at)
	if b.to == "" {
		return next, nil
	}
	return slices.Insert(next, min(max(b.place, 1)-1, len(next)), b.to), nil
}

// widens asks before something runs without asking.
func widens(what string, kinds []*approvalsv1.Kind) *link.Question {
	q := &link.Question{Title: "Let this run without asking you?", Text: plain(what) + "\nThe agent runs it from now on, in every conversation of the profile.", Yes: "Let it run", Danger: true}
	if at := slices.IndexFunc(kinds, func(k *approvalsv1.Kind) bool { return k.GetValue() == what }); at >= 0 {
		q.Title = "Let every command of this kind run without asking you?"
		q.Text = kinds[at].GetTitle() + "\n" + sentence(kinds[at].GetAbout()) + "\nThe agent runs all of them from now on, in every conversation of the profile."
	}
	return q
}

// gate are the changes to the rules, which the list, its dialogs and the trial share.
type gate struct {
	allow    link.Doing[string, struct{}]
	disallow link.Doing[string, struct{}]
	block    link.Doing[block, struct{}]
}

// useGate is a hook that returns the changes to the rules. done runs after each that worked.
func useGate(c *state.Ctx, now standing, inline bool, done func()) gate {
	kinds, blocked := now.GetKinds(), now.blocked
	over := func(link.Outcome) {
		if done != nil {
			done()
		}
	}
	return gate{
		allow: link.Do(c, link.Act[string]{Name: "Let it run without asking", Inline: inline, Done: func(_ string, out link.Outcome) { over(out) },
			Ask: func(what string) *link.Question { return widens(what, kinds) }, Call: allowing}),

		disallow: link.Do(c, link.Act[string]{Name: "Remove the rule", Inline: inline, Done: func(_ string, out link.Outcome) { over(out) },
			Ask: func(what string) *link.Question {
				return &link.Question{Title: "Remove this rule?", Text: plain(what) + "\nWhat it let run without asking goes by the mode again.", Yes: "Remove"}
			},
			Call: func(ctx context.Context, conn link.Conn, what string) (link.Outcome, error) {
				_, err := approvalsv1connect.NewApprovalsServiceClient(conn).Disallow(ctx, &approvalsv1.DisallowRequest{Patterns: []string{what}, RequestId: rand.Text()})
				return link.Did("The rule is gone. What it let run goes by the mode again."), err
			}}),
		block: link.Do(c, link.Act[block]{Name: "Change the blocked commands", Inline: inline, Done: func(_ block, out link.Outcome) { over(out) }, Ask: func(b block) *link.Question { return unblocks(b, blocked.GetConsent()) }, Call: blocking}),
	}
}

type rulesProps struct {
	trying trial
	try    func(trial)
}

// rules lists what decides without asking: what runs, what never does, and what the server suggests from what was approved before.
var rules = component.New(func(c *state.Ctx, p rulesProps) element.Node {
	words := link.Words(c)
	now := useStanding(c)
	editing, edit := state.UseState[*rule](c, nil)
	adding, add := state.UseState(c, false)
	suggesting, suggest := state.UseState(c, false)
	value, _ := now.Value()
	kinds := value.GetKinds()
	gate := useGate(c, value, false, now.Reload)

	proposed := link.Load(c, func(ctx context.Context, conn link.Conn) (*approvalsv1.SuggestResponse, error) {
		if !suggesting {
			return &approvalsv1.SuggestResponse{}, nil
		}
		return approvalsv1connect.NewApprovalsServiceClient(conn).Suggest(ctx, &approvalsv1.SuggestRequest{})
	}, suggesting, len(value.GetEntries()))

	list := ui.Show(now, func(now standing) element.Node {
		var items []rule
		for i, entry := range now.GetEntries() {
			items = append(items, rule{does: runs, at: i, entry: entry})
		}
		blocked := blockedOf(now.blocked)
		for i, text := range blocked {
			items = append(items, rule{does: never, at: i, blocked: text})
		}
		found, _ := proposed.Value()
		for _, proposal := range found.GetProposals() {
			items = append(items, rule{does: runs, proposal: proposal})
		}
		look := ui.Can("Suggestions from what you approved", "u", func() { suggest(!suggesting) })
		if suggesting {
			look.Label = "Hide the suggestions"
		}
		page := []ui.Command{ui.Can("Add a rule", "n", func() { add(true) }), ui.Can("Try a command", "t", func() { p.try(trial{open: true}) }), look}
		var looked element.Node
		switch {
		case !suggesting:
		case proposed.Err() != nil:
			looked = ui.Show(proposed, func(*approvalsv1.SuggestResponse) element.Node { return nil })
		case proposed.Phase() == link.Loading:
			looked = component.Spinner(component.SpinnerProps{Label: "Looking through what you approved"})
		case len(found.GetProposals()) == 0:
			looked = ui.Status(ui.Plain, fmt.Sprintf("The server has nothing to suggest. It looked at what you approved %d times or more in the last %d days, and it leaves out what is too risky to run unasked.", found.GetMinCount(), found.GetDays()))
		}
		return ui.Page([]element.Node{ui.Buttons(false, page...)}, looked, ui.Browse(ui.Browser[rule]{
			Label: "Rules", Items: items, Page: page, Key: rule.key,
			Group: func(r rule) string {
				switch {
				case r.proposal != nil:
					return "Suggested"
				case r.does == never:
					return now.blocked.GetTitle() + ": never run, whatever the mode"
				}
				return "Allowed: run without asking you"
			},
			Row: func(r rule) ui.Row {
				switch {
				case r.proposal != nil:
					return ui.Row{Name: plain(r.value()), Status: words.N(r.proposal.GetCount(), "approved once", "approved %s times", words.Number(r.proposal.GetCount()))}
				case r.does == never:
					return ui.Row{State: ui.Off, Name: plain(r.blocked), Status: "never runs"}
				case r.entry.GetUnset() != "":
					return ui.Row{State: ui.Failed, Name: plain(r.entry.GetTitle()), Status: "broken"}
				case r.entry.GetKind() == whole:
					return ui.Row{State: ui.Attention, Name: plain(r.entry.GetTitle()), Status: "a whole kind"}
				}
				return ui.Row{State: ui.Good, Name: plain(r.entry.GetTitle()), Status: "runs"}
			},
			Commands: func(r rule) []ui.Command {
				switch {
				case r.proposal != nil:
					return []ui.Command{ui.Do("Let it run", "l", gate.allow, r.value())}
				case r.does == never:
					return []ui.Command{ui.Can("Change or move it", "e", func() { edit(&r) }), ui.Do("Remove", "delete", gate.block, block{old: r.blocked, at: r.at + 1})}
				}
				return []ui.Command{ui.Can("Change it", "e", func() { edit(&r) }), ui.Do("Remove", "delete", gate.disallow, r.value())}
			},
			Detail: func(r rule) element.Node { return r.detail(now, len(blocked)) },
			Empty:  ui.Empty("No rules", "Without a rule the mode decides about every risky command.", page[0]),
		}))
	})

	var dialog element.Node
	switch {
	case p.trying.open:
		dialog = tryout(tryProps{start: p.trying.command, now: value, close: func() { p.try(trial{}) }, done: now.Reload})
	case adding:
		dialog = addRule(ruleProps{kinds: kinds, now: value, close: func() { add(false) }, done: now.Reload})
	case editing != nil:
		dialog = editRule(ruleProps{rule: *editing, kinds: kinds, now: value, close: func() { edit(nil) }, done: now.Reload})
	}
	return element.Fragment(list, dialog)
})

func (r rule) detail(now standing, blocked int) element.Node {
	switch {
	case r.proposal != nil:
		examples := []element.Node{}
		for _, example := range r.proposal.GetExamples() {
			examples = append(examples, code(example))
		}
		return detail(ui.Sheet(ui.Fact{Label: "Covers", Value: map[string]string{"glob": "Every command that fits the pattern", "class": "Every command of this kind"}[r.proposal.GetKind()]},
			ui.Fact{Label: "Kinds", Value: strings.Join(r.proposal.GetClasses(), ", ")}), part("You approved", examples...))
	case r.does == never:
		return detail(code(r.blocked), component.Text(now.blocked.GetDescription(), ui.Prose), ui.Quiet(now.blocked.GetHelp(), ui.Prose),
			ui.Sheet(ui.Fact{Label: "Place", Value: fmt.Sprintf("%d of %d", r.at+1, blocked), Notes: []string{"Every one of them counts, whatever its place."}}))
	}
	var broken element.Node
	if r.entry.GetUnset() != "" {
		broken = ui.Status(ui.Failed, r.entry.GetUnset())
	}
	facts := []ui.Fact{{Label: "What it lets run", Value: r.entry.GetThrough()}}
	if r.entry.GetAbout() != "" {
		facts = append(facts, ui.Fact{Label: "Asks otherwise", Value: r.entry.GetAbout()})
	}
	return detail(code(r.entry.GetValue()), broken, ui.Sheet(facts...), ui.Quiet("icebath keeps these sorted: kinds, then patterns, then commands. Which one stands first makes no difference.", ui.Prose))
}

type ruleProps struct {
	rule  rule
	kinds []*approvalsv1.Kind
	now   standing
	close func()
	done  func()
}

// saved ends a dialog whose change worked, and says how it went.
func (p ruleProps) saved(l *link.Link, out link.Outcome) {
	if out.Text() != "" {
		l.Tell(link.Notice{ID: "rule", Tone: out.Tone, Title: "Rules", Body: out.Text()})
	}
	p.done()
	p.close()
}

// writing is a rule as the dialog holds it.
type writing struct {
	does, text, kind string
	place            float64
}

// addRule adds a rule: something that never runs, something that runs without asking, or a whole kind that does.
var addRule = component.New(func(c *state.Ctx, p ruleProps) element.Node {
	l := state.Use(c, link.Current)
	add := link.Do(c, link.Act[writing]{Name: "Add a rule", Inline: true, Done: func(_ writing, out link.Outcome) { p.saved(l, out) },
		Ask: func(w writing) *link.Question {
			switch w.does {
			case runs:
				return widens(strings.TrimSpace(w.text), p.kinds)
			case whole:
				return widens(w.kind, p.kinds)
			}
			return nil
		},
		Call: func(ctx context.Context, conn link.Conn, w writing) (link.Outcome, error) {
			if w.does == never {
				return blocking(ctx, conn, block{to: strings.TrimSpace(w.text)})
			}
			what := strings.TrimSpace(w.text)
			if w.does == whole {
				what = w.kind
			}
			return allowing(ctx, conn, what)
		}})
	return sheet("Add a rule", "Add it", false, writing{does: never}, add.Submit, p.close, func(w state.Binding[writing]) []element.Node {
		all := []element.Node{component.RadioGroup(component.RadioGroupProps[string]{Field: component.Field[string]{Label: "What it does", Value: w.Field(func(w *writing) *string { return &w.does })},
			Choices: component.Choices[string]{Options: []component.Choice[string]{
				option(never, "Never run a command", "Whatever the mode.", never),
				option(runs, "Run a command unasked", "One, or all that fit a pattern.", runs),
				option(whole, "Run a whole kind unasked", "Every risky command of it.", whole)}}})}
		if w.Get().does == whole {
			kinds := make([]component.Choice[string], 0, len(p.kinds))
			for _, k := range p.kinds {
				if !k.GetAllowed() {
					kinds = append(kinds, option("kind-"+k.GetValue(), k.GetTitle(), k.GetAbout(), k.GetValue()))
				}
			}
			return append(all, ui.Select(component.SelectProps[string]{Field: component.Field[string]{Label: "Kind", Required: true, Value: w.Field(func(w *writing) *string { return &w.kind })},
				Choices: component.Choices[string]{Options: kinds, Filter: component.Filter{Show: true}}, Placeholder: "Choose a kind"}))
		}
		return append(all, typed(field{label: "Command or pattern", hint: "An exact command, or a pattern in which * stands for anything.", sample: "npm run *", need: true, first: true}, w.Field(func(w *writing) *string { return &w.text })))
	})
})

// allowing lets what a command, a pattern or a kind covers run without asking.
func allowing(ctx context.Context, conn link.Conn, what string) (link.Outcome, error) {
	saved, err := approvalsv1connect.NewApprovalsServiceClient(conn).Allow(ctx, &approvalsv1.AllowRequest{Patterns: []string{what}, RequestId: rand.Text()})
	if err == nil && len(saved.GetAdded()) == 0 {
		return link.Outcome{Tone: link.Note, Said: "That rule was there already."}, nil
	}
	return link.Did("It runs without asking you from now on: " + plain(what)), err
}

// blocking changes the commands that never run. It reads the list first, so a change someone else made is not undone.
func blocking(ctx context.Context, conn link.Conn, b block) (link.Outcome, error) {
	settings := configv1connect.NewConfigServiceClient(conn)
	now, err := settings.Get(ctx, &configv1.GetRequest{Key: blockedKey})
	if err != nil {
		return link.Outcome{}, err
	}
	next, err := b.apply(blockedOf(now.GetSetting()))
	if err != nil {
		return link.Outcome{}, err
	}
	items := make([]any, len(next))
	for i, item := range next {
		items[i] = item
	}
	value, err := icebath.EncodeValue(items)
	if err != nil {
		return link.Outcome{}, err
	}
	saved, err := settings.Set(ctx, &configv1.SetRequest{Key: blockedKey, Value: value, Consented: link.Consented(ctx)})
	return link.Did(cmp.Or(saved.GetNote(), "Saved.")), err
}

// unblocks asks before a command that never ran can run. loses is what the server says the person gives up.
func unblocks(b block, loses string) *link.Question {
	if b.old == "" || b.old == b.to {
		return nil // It blocks more, or the same in another place.
	}
	return &link.Question{Title: "Take this block away?", Text: lined(plain(b.old), loses, "The other rules and the mode decide about it then."), Yes: "Take it away", Danger: true}
}

// editRule changes the text of a rule, and the place of a blocked command.
var editRule = component.New(func(c *state.Ctx, p ruleProps) element.Node {
	l := state.Use(c, link.Current)
	was := p.rule.value()
	blocked := blockedOf(p.now.blocked)
	of := func(w writing) block {
		return block{old: was, at: p.rule.at + 1, to: strings.TrimSpace(w.text), place: int(w.place)}
	}
	change := link.Do(c, link.Act[writing]{Name: "Change the rule", Inline: true, Done: func(_ writing, out link.Outcome) { p.saved(l, out) },
		Ask: func(w writing) *link.Question {
			if p.rule.does == never {
				return unblocks(of(w), p.now.blocked.GetConsent())
			}
			return widens(strings.TrimSpace(w.text), p.kinds)
		},
		Call: func(ctx context.Context, conn link.Conn, w writing) (link.Outcome, error) {
			if p.rule.does == never {
				return blocking(ctx, conn, of(w))
			}
			_, err := approvalsv1connect.NewApprovalsServiceClient(conn).Change(ctx, &approvalsv1.ChangeRequest{Old: was, New: strings.TrimSpace(w.text), RequestId: rand.Text()})
			return link.Did("The rule is changed: " + plain(strings.TrimSpace(w.text))), err
		}})
	title, hint := "Change what runs without asking", "An exact command, or a pattern in which * stands for anything."
	if p.rule.does == never {
		title, hint = "Change what never runs", p.now.blocked.GetHelp()
	}
	return sheet(title, "Change it", false, writing{text: was, place: float64(p.rule.at + 1)}, change.Submit, p.close, func(w state.Binding[writing]) []element.Node {
		all := []element.Node{typed(field{label: "Command or pattern", hint: hint, need: true, first: true}, w.Field(func(w *writing) *string { return &w.text }))}
		if p.rule.does == never && len(blocked) > 1 {
			all = append(all, component.NumberInput(component.NumberInputProps{Label: "Place in the list", Hint: fmt.Sprintf("From 1 to %d.", len(blocked)), Min: 1, Max: float64(len(blocked)), Width: 12,
				Value: w.Field(func(w *writing) *float64 { return &w.place })}))
		}
		return all
	})
})
