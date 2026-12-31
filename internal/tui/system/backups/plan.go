package backups

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1/migratev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type plannerProps struct {
	ask    *migratev1.Ask
	source *migratev1.Source
	close  func()
}

// draftPlan is an import as the person shapes it: what they ask for, and what the server says that comes to. The server keeps no copy.
type draftPlan struct {
	ask  *migratev1.Ask
	plan *migratev1.PlanResponse
}

// edit is one change to the plan.
type edit struct {
	key, option string
	kind        migratev1.EditKind
}

// applying is an import of a plan the person saw. The server refuses it when the other program's files changed since.
type applying struct {
	draftPlan
	items int
}

// planner shows what an import would bring, item by item, before anything is written, and imports what the person took.
var planner = component.New(func(c *state.Ctx, p plannerProps) element.Node {
	words := link.Words(c)
	now, keep := state.UseState(c, draftPlan{ask: p.ask})
	open, show := state.UseState(c, wanted(""))
	plan := link.Do(c, link.Act[*migratev1.Ask]{Name: "Read what would come", Inline: true, Call: func(ctx context.Context, conn link.Conn, ask *migratev1.Ask) (link.Outcome, error) {
		made, err := migratev1connect.NewMigrateServiceClient(conn).Plan(ctx, &migratev1.PlanRequest{Ask: ask})
		if err == nil {
			keep(draftPlan{ask, made})
		}
		return link.Outcome{}, err
	}})
	change := link.Do(c, link.Act[edit]{Name: "Change the import", Inline: true, Call: func(ctx context.Context, conn link.Conn, e edit) (link.Outcome, error) {
		made, err := migratev1connect.NewMigrateServiceClient(conn).Edit(ctx, &migratev1.EditRequest{Ask: now.ask, Key: e.key, Kind: e.kind, Option: e.option})
		if err == nil {
			keep(draftPlan{made.GetAsk(), made.GetPlan()})
		}
		return link.Did(made.GetSaid()), err
	}})
	apply := link.Task(c, link.Job[applying, archive.State]{Name: "Import", Inline: true,
		Ask: func(a applying) *link.Question {
			q := &link.Question{Title: words.N(a.items, "Import one item?", "Import %d items?", a.items), Yes: "Import", Danger: true,
				Text: "They go into the profile " + a.plan.GetProfile() + ". A snapshot is taken first, and the import can be undone."}
			if a.plan.GetMade() {
				q.Text = "They go into the new profile " + a.plan.GetProfile() + ", which is made for them."
			}
			for _, i := range a.plan.GetItems() {
				if i.GetComes() && i.GetAsk() != "" {
					q.Text += "\n" + i.GetTitle() + ": " + i.GetAsk()
				}
			}
			if a.ask.GetKeys() {
				q.Text += "\nKeys and passwords come with it."
			}
			if len(a.plan.GetRunning()) > 0 {
				q.Text += "\n" + a.plan.GetTitle() + " is running and may change its files meanwhile: " + archive.Clean(strings.Join(a.plan.GetRunning(), ", "))
			}
			return q
		},
		Run: func(ctx context.Context, w *icebath.Client, a applying, tell func(archive.State)) (link.Outcome, error) {
			ask := proto.CloneOf(a.ask)
			ask.Anyway = len(a.plan.GetRunning()) > 0 // The question named what runs.
			return link.Drain(func(ctx context.Context, conn link.Conn, a applying) (icebath.Stream[migratev1.ApplyResponse], error) {
				return migratev1connect.NewMigrateServiceClient(conn).Apply(ctx, &migratev1.ApplyRequest{Ask: ask, Digest: a.plan.GetDigest()})
			}, func(a applying, now archive.State, m *migratev1.ApplyResponse) (archive.State, *link.Outcome) {
				now.Total = a.items
				return step(words, now, m, "Importing")
			})(ctx, w, a, tell)
		}})
	state.UseEffect(c, func() state.Cleanup {
		// A program that takes pasted text has nothing to read before the person pasted some.
		if p.ask.GetPlace() == "" && p.source.GetPasted() {
			show(creating)
		} else {
			plan.Run(p.ask)
		}
		return nil
	}, state.OnMount)

	coming := 0
	for _, i := range now.plan.GetItems() {
		if i.GetComes() {
			coming++
		}
	}
	bring := ui.Do(words.N(coming, "Import one item", "Import %d items", coming), "i", apply, applying{now, coming})
	bring.Disabled = bring.Disabled || coming == 0 || plan.Pending() || change.Pending()
	out, over := apply.Outcome()
	finished := over && !apply.Pending() && out.OK() && out.Err == nil
	if now.plan == nil {
		bring.Label = "Import"
	}
	commands := []ui.Command{bring, ui.Can("Choose what to bring", "c", func() { show(creating) }), ui.Can("Back to the programs", "b", p.close)}
	switch {
	case finished:
		commands = commands[2:]
	case over && !apply.Pending():
		commands = append(commands, ui.Do("Read it again", "r", plan, now.ask))
	}
	title := cmp.Or(now.plan.GetTitle(), p.source.GetTitle())
	var body element.Node
	switch {
	case finished:
		body = component.Col(component.Props{Style: ui.Fill}, planKeys(keysProps{commands}), came(apply.State().Lines))
	case now.plan != nil:
		body = planList(planListProps{plan: now.plan, change: change, page: commands})
	case plan.Pending():
		body = component.Spinner(component.SpinnerProps{Label: "Reading what " + title + " has"})
	}
	if now.plan == nil {
		body = component.Col(component.Props{}, planKeys(keysProps{commands}), body)
	}
	return ui.Page([]element.Node{ui.Title(title), ui.Quiet(archive.Clean(now.plan.GetPlace().GetPath()), ui.Line), ui.Buttons(coming > 0, commands...)},
		news(told(apply, archive.Show(words, apply)), told(plan, ui.Outcome(plan), notes(now.plan)), told(change, ui.Outcome(change))), body,
		askDialog(askProps{open: open == creating, ask: now.ask, source: p.source, close: func() { show("") }, plan: plan}))
})

// came lists how each item of a finished import went, in the server's words.
func came(lines []archive.Line) element.Node {
	rows := make([]element.Node, len(lines))
	for i, l := range lines {
		rows[i] = ui.Status(l.State, l.Text)
	}
	return component.ScrollView(component.ScrollViewProps{Label: "What came", Style: ui.Fill}, component.Col(component.Props{FlexShrink: style.Off}, rows...))
}

type keysProps struct{ commands []ui.Command }

// planKeys registers the commands of a plan that has no list yet.
var planKeys = component.New(func(c *state.Ctx, p keysProps) element.Node {
	ui.UseCommands(c, p.commands...)
	return nil
})

// notes shows what the server says about the plan as a whole, and what it cannot bring.
func notes(plan *migratev1.PlanResponse) element.Node {
	var rows []element.Node
	for _, note := range plan.GetNotes() {
		rows = append(rows, ui.Quiet(archive.Clean(note), ui.Prose))
	}
	for _, left := range plan.GetLeft() {
		rows = append(rows, ui.Status(ui.Off, "Does not come: "+archive.Clean(left)))
	}
	if len(rows) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, rows...)
}

type planListProps struct {
	plan   *migratev1.PlanResponse
	change link.Doing[edit, struct{}]
	page   []ui.Command
}

var planList = component.New(func(c *state.Ctx, p planListProps) element.Node {
	order, titles := map[string]int{}, map[string]string{}
	for i, kind := range p.plan.GetKinds() {
		order[kind.GetId()], titles[kind.GetId()] = i, kind.GetTitle()
	}
	items := slices.Clone(p.plan.GetItems())
	slices.SortStableFunc(items, func(a, b *migratev1.Item) int { return order[a.GetKind()] - order[b.GetKind()] })
	return ui.Browse(ui.Browser[*migratev1.Item]{Label: "What would come", Items: items, Key: (*migratev1.Item).GetKey, Page: p.page,
		Group: func(i *migratev1.Item) string { return cmp.Or(titles[i.GetKind()], i.GetKind()) },
		Row: func(i *migratev1.Item) ui.Row {
			at, word := fits(i)
			return ui.Row{State: at, Name: archive.Clean(i.GetTitle()), About: archive.Clean(i.GetShown()), Status: word}
		},
		Detail: func(i *migratev1.Item) element.Node { return itemDetail(i) },
		Commands: func(i *migratev1.Item) []ui.Command {
			if i.GetState() == migratev1.State_STATE_REFUSED {
				return nil
			}
			label := "Take it"
			if i.GetComes() {
				label = "Leave it out"
			}
			all := []ui.Command{ui.Do(label, "t", p.change, edit{key: i.GetKey(), kind: migratev1.EditKind_EDIT_KIND_TAKE})}
			if len(i.GetSettles()) > 0 {
				all = append(all, ui.Do("Settle it another way", "s", p.change, edit{key: i.GetKey(), kind: migratev1.EditKind_EDIT_KIND_SETTLE}))
			}
			return append(all, ui.Do("All of this part", "a", p.change, edit{key: i.GetKey(), kind: migratev1.EditKind_EDIT_KIND_PART}))
		},
		Empty: ui.Empty("Nothing to bring", "The server found nothing there that this profile lacks.", ui.Can("Choose what to bring", "c", p.page[min(1, len(p.page)-1)].Run))})
})

// fits says whether an item comes, and how it meets what the profile has.
func fits(i *migratev1.Item) (ui.State, string) {
	switch {
	case i.GetState() == migratev1.State_STATE_REFUSED:
		return ui.Failed, "cannot come"
	case i.GetComes() && i.GetAsk() != "":
		return ui.Attention, "comes, read why it asks"
	case i.GetComes() && i.GetState() == migratev1.State_STATE_DIFFERS:
		return ui.Attention, "comes, " + map[string]string{"replace": "replaces yours", "rename": "beside yours", "merge": "merged with yours"}[i.GetSettle()]
	case i.GetComes():
		return ui.Good, "comes"
	case i.GetState() == migratev1.State_STATE_SAME:
		return ui.Off, "you have it"
	case i.GetState() == migratev1.State_STATE_DIFFERS:
		return ui.Attention, "yours stays"
	}
	return ui.Off, "left out"
}

func itemDetail(i *migratev1.Item) element.Node {
	var facts []ui.Fact
	add := func(label, value string, at ui.State, notes ...string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: archive.Clean(value), State: at, Notes: notes})
		}
	}
	add("Asks first", i.GetAsk(), ui.Attention)
	add("Why not", i.GetWhy(), ui.Failed)
	add("What it is", i.GetShown(), ui.Plain)
	add("What happens", i.GetDoes(), ui.Plain)
	add("You have", i.GetHeld(), ui.Plain)
	add("From", i.GetFrom(), ui.Plain)
	add("Goes to", i.GetTo(), ui.Plain)
	add("Note", i.GetNote(), ui.Plain)
	add("Since the last import", map[migratev1.Again]string{migratev1.Again_AGAIN_UNCHANGED: "Unchanged there", migratev1.Again_AGAIN_CHANGED: "Changed there",
		migratev1.Again_AGAIN_EDITED: "Changed there and here", migratev1.Again_AGAIN_DROPPED: "You left it out then"}[i.GetAgain()], ui.Plain)
	if i.GetSecret() {
		add("Secret", "It holds a key or a password, which shows masked", ui.Attention)
	}
	return ui.Sheet(facts...)
}

type askProps struct {
	open   bool
	ask    *migratev1.Ask
	source *migratev1.Source
	close  func()
	plan   link.Doing[*migratev1.Ask, struct{}]
}

var askDialog = component.New(func(c *state.Ctx, p askProps) element.Node {
	return dialog("What to bring from "+p.source.GetTitle(), p.open, p.close, func() element.Node { return askForm(p) })
})

// asking is an Ask as a form holds it.
type asking struct {
	options            []string
	settle, into, text string
	values             string // One value per field, a line each.
	keys               bool
}

// askForm asks for the parts of an import at once. The plan is read again for the answer, and the form stays open when that fails.
var askForm = component.New(func(c *state.Ctx, p askProps) element.Node {
	start := asking{settle: p.ask.GetSettle(), into: p.ask.GetInto(), text: p.ask.GetText(), keys: p.ask.GetKeys()}
	fields := p.source.GetFields()
	values := make([]string, len(fields))
	for i, f := range fields {
		values[i] = p.ask.GetValues()[f.GetName()]
	}
	start.values = strings.Join(values, "\n")
	parts := make([]component.Choice[string], len(p.source.GetOptions()))
	for i, o := range p.source.GetOptions() {
		parts[i] = component.Choice[string]{Item: component.Item{Label: o.GetTitle(), Description: o.GetAbout()}, Value: o.GetId()}
		if on := !o.GetOff(); on && !slices.Contains(p.ask.GetWithout(), o.GetId()) || slices.Contains(p.ask.GetWith(), o.GetId()) {
			start.options = append(start.options, o.GetId())
		}
	}
	line := func(v state.Binding[asking], i int) state.Binding[string] {
		at := func(all string) []string {
			return append(strings.Split(all, "\n"), make([]string, len(fields))...)[:len(fields)]
		}
		whole := v.Field(func(a *asking) *string { return &a.values })
		return state.Bind(at(whole.Get())[i], func(next string) {
			all := at(whole.Get())
			all[i] = strings.ReplaceAll(next, "\n", " ")
			whole.Set(strings.Join(all, "\n"))
		})
	}
	return component.Form(component.FormProps[asking]{Field: component.Field[asking]{Value: state.Default(start)}, Action: func(ctx context.Context, a asking) error {
		if p.ask.GetPlace() == "" && strings.TrimSpace(a.text) == "" {
			return errors.New("Paste the export first.")
		}
		// The choices made for single items belong to the plan before this one.
		ask := &migratev1.Ask{Source: p.ask.GetSource(), Place: p.ask.GetPlace(), Text: a.text, Settle: a.settle, Into: strings.TrimSpace(a.into), Keys: a.keys, Values: map[string]string{}}
		for _, o := range p.source.GetOptions() {
			switch taken := slices.Contains(a.options, o.GetId()); {
			case taken && o.GetOff():
				ask.With = append(ask.With, o.GetId())
			case !taken && !o.GetOff():
				ask.Without = append(ask.Without, o.GetId())
			}
		}
		for i, value := range strings.Split(a.values, "\n") {
			if i < len(fields) && strings.TrimSpace(value) != "" {
				ask.Values[fields[i].GetName()] = strings.TrimSpace(value)
			}
		}
		if err := p.plan.Submit(ctx, ask); err != nil {
			return err
		}
		p.close()
		return nil
	}, Render: func(v state.Binding[asking]) element.Node {
		nodes := []element.Node{}
		if p.source.GetPasted() {
			nodes = append(nodes, component.TextArea(component.TextAreaProps{TextField: component.TextField{Placeholder: "Paste the export of " + p.source.GetTitle(), Field: component.Field[string]{
				Props: component.Props{Label: "Export", Height: 6}, Hint: p.source.GetPrompt(), Value: v.Field(func(a *asking) *string { return &a.text })}}}))
		}
		nodes = append(nodes, component.MultiSelect(component.MultiSelectProps[string]{Choices: component.Choices[string]{Options: parts},
			Field: component.Field[[]string]{Props: component.Props{Label: "Parts", MaxHeight: 8}, Value: v.Field(func(a *asking) *[]string { return &a.options })}}),
			check("Keys, tokens and passwords", "", v.Field(func(a *asking) *bool { return &a.keys })),
			ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: []component.Choice[string]{
				{Item: component.Item{Label: "Decide one by one"}}, {Item: component.Item{Label: "Keep mine"}, Value: "keep"}, {Item: component.Item{Label: "Replace mine"}, Value: "replace"},
				{Item: component.Item{Label: "Bring it under another name"}, Value: "rename"}}},
				Field: component.Field[string]{Props: component.Props{Label: "When I have it already", Style: style.Style{Width: 36}}, Value: v.Field(func(a *asking) *string { return &a.settle })}}),
			component.Input(component.InputProps{TextField: component.TextField{Placeholder: "This profile", Field: component.Field[string]{Props: component.Props{Label: "Into a new profile"},
				Value: v.Field(func(a *asking) *string { return &a.into })}}}))
		for i, f := range fields {
			nodes = append(nodes, component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Key: f.GetName(), Label: f.GetTitle()}, Hint: f.GetAbout(), Value: line(v, i)}}}))
		}
		return component.ScrollView(component.ScrollViewProps{Label: "Choices", Style: style.Style{MaxHeight: style.Full}},
			component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, append(nodes, submit("Show what comes"))...))
	}})
})
