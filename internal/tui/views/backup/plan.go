package backup

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	"google.golang.org/protobuf/proto"

	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Ways to settle a conflict between an item and the profile.
const (
	settleKeep    = "keep"
	settleReplace = "replace"
	settleRename  = "rename"
	settleMerge   = "merge"
)

// cloned returns a copy of an import request.
func cloned(a *migratev1.Ask) *migratev1.Ask {
	return proto.Clone(a).(*migratev1.Ask)
}

// planned is the current state of an import that the user is editing.
type planned struct {
	round int                     // Number of changes so far
	ask   *migratev1.Ask          // The import request
	plan  *migratev1.PlanResponse // The server's plan for ask, or nil if it has to be fetched
	said  string                  // The server's description of the last edit
}

// planner edits an import. The server applies every edit, and the client keeps the import between edits.
type planner struct {
	env   *kit.Env
	mu    sync.Mutex // Held during an edit, so that the next edit builds on its result
	store *state.Store[planned]
}

// set changes the import request and fetches a new plan.
func (p *planner) set(change func(*migratev1.Ask)) {
	p.store.Update(func(now planned) planned {
		next := cloned(now.ask)
		change(next)
		return planned{round: now.round + 1, ask: next}
	})
}

// edit asks the server to change an item or a part in the plan.
func (p *planner) edit(ctx context.Context, request *migratev1.EditRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	from := p.store.Get()
	request.Ask = from.ask
	if err := ready(ctx, p.env, from.ask); err != nil {
		return err
	}
	answer, err := importer(p.env).Edit(ctx, request)
	if err != nil {
		return err
	}
	p.store.Update(func(now planned) planned {
		if now.round != from.round {
			// The user has made another change in the meantime. Keep that change.
			return now
		}
		return planned{round: now.round + 1, ask: answer.GetAsk(), plan: answer.GetPlan(), said: answer.GetSaid()}
	})
	return nil
}

// planProps are the props of planPage.
type planProps struct {
	ask  *migratev1.Ask // The initial import request
	kept *shelf
}

// planPage shows an import's plan, where the user can change it and start the import.
var planPage = component.New(func(c *state.Ctx, props planProps) element.Node {
	env := kit.Use(c)
	p := state.UseMemo(c, func() *planner {
		return &planner{env: env, store: state.NewStore(planned{ask: cloned(props.ask)})}
	}, state.OnMount)
	now := state.Use(c, p.store)
	tab, setTab := state.UseState(c, "items")
	sources := useSources(c)
	source := sourceNamed(sources.Value.GetSources(), now.ask.GetSource())
	read := steady(c, kit.UseQuery(c, func(ctx context.Context) (*migratev1.PlanResponse, error) {
		if now.plan != nil {
			return now.plan, nil
		}
		if err := ready(ctx, env, now.ask); err != nil {
			return nil, err
		}
		return importer(env).Plan(ctx, &migratev1.PlanRequest{Ask: now.ask})
	}, now.round))
	plan := read.Value
	comes := 0
	for _, i := range plan.GetItems() {
		if i.GetComes() {
			comes++
		}
	}
	reload := func() { p.set(func(*migratev1.Ask) {}) }

	question := kit.N(comes, "Import %s item from %s into the profile %s?", "Import %s items from %s into the profile %s?",
		kit.Number(comes), plan.GetTitle(), plan.GetProfile())
	question += " " + kit.T("The server first takes a snapshot of every profile, unless this is turned off in the settings. You can undo an import.")
	missing := ""
	if err, ok := errors.AsType[*unmade](read.Err); ok {
		missing = err.name
	}
	var busy, above, said element.Node
	if read.Pending && read.Loaded {
		busy = component.Spinner(component.SpinnerProps{Label: kit.T("Planning")})
	}
	if plan != nil {
		above = planHead(plan)
	}
	if now.said != "" {
		said = kit.Banner(style.Primary, now.said)
	}
	if read.Err != nil && tab != "items" {
		// The items tab already shows why there is no plan.
		said = kit.Banner(style.Warning, kit.Said(read.Err))
	}
	return kit.Body(kit.BodyProps{Group: kit.T("Import"), Actions: []kit.Action{
		{Label: kit.T("Import"), Key: "i", Primary: true, Disabled: comes == 0 || read.Pending || read.Err != nil, Confirm: question,
			Do: func() { apply(env, props.kept, now.ask, plan, reload) }},
		{Label: kit.T("Create the profile"), Key: "m", Hidden: missing == "", Primary: true, Run: func(ctx context.Context) error {
			err := makeProfile(ctx, env, missing)
			if err == nil {
				reload()
			}
			return err
		}},
		{Label: kit.T("Plan again"), Key: "r", Do: reload},
	}}, busy, above, said, hold(tabs(state.Bind(tab, setTab),
		kit.Tab{ID: "items", Label: kit.T("Items"), Badge: count(len(plan.GetItems())), Content: kit.Load(read, func(r *migratev1.PlanResponse) element.Node {
			return itemsTable(p, source, r)
		})},
		kit.Tab{ID: "parts", Label: kit.T("Parts"), Content: partsTable(p, source, now.ask, plan)},
		// The key resets the fields whenever the import changes.
		kit.Tab{ID: "options", Label: kit.T("Options"), Content: optionsForm(optionsProps{planner: p, source: source, ask: now.ask,
			parts: partNames(plan)}).Key(kit.Number(now.round))},
		kit.Tab{ID: "notes", Label: kit.T("Notes"), Badge: count(len(plan.GetNotes()) + len(plan.GetLeft())), Content: scroll(
			lines(kit.T("Notes"), plan.GetNotes()),
			lines(kit.T("Not supported by icebath"), plan.GetLeft()),
			nothing(plan),
		)},
	)))
})

// nothing shows a message if the plan does not have any notes.
func nothing(plan *migratev1.PlanResponse) element.Node {
	if len(plan.GetNotes())+len(plan.GetLeft()) > 0 {
		return nil
	}
	return kit.Quiet(kit.T("There are no notes about this import."))
}

// planHead shows the import's source, its target profile and its item counts.
func planHead(plan *migratev1.PlanResponse) element.Node {
	var comes, same, conflicts, refused int
	for _, i := range plan.GetItems() {
		switch {
		case i.GetComes():
			comes++
		case i.GetState() == migratev1.State_STATE_REFUSED:
			refused++
		case conflicting(i):
			conflicts++
		case i.GetState() == migratev1.State_STATE_SAME || i.GetAgain() == migratev1.Again_AGAIN_UNCHANGED:
			same++
		}
	}
	into := plan.GetProfile()
	if plan.GetMade() {
		into = kit.T("%s, a new profile", into)
	}
	counts := []string{kit.N(comes, "%s item to import", "%s items to import", kit.Number(comes))}
	if same > 0 {
		counts = append(counts, kit.T("%s already here", kit.Number(same)))
	}
	if conflicts > 0 {
		counts = append(counts, kit.N(conflicts, "%s conflict", "%s conflicts", kit.Number(conflicts)))
	}
	if refused > 0 {
		counts = append(counts, kit.T("%s cannot be imported", kit.Number(refused)))
	}
	from := kit.Or(plain(plan.GetPlace().GetPath()), kit.T("a pasted export"))
	var runs element.Node
	if len(plan.GetRunning()) > 0 {
		runs = kit.Banner(style.Warning, kit.T("%s is running: %s. Stop it before the import so that its files do not change in the meantime.",
			plan.GetTitle(), strings.Join(plan.GetRunning(), ", ")))
	}
	return component.Col(component.Props{Key: "head", FlexShrink: style.Off},
		kit.Quiet(kit.T("From %s into %s", from, into)),
		kit.Strong(strings.Join(counts, ", ")),
		runs,
	)
}

// conflicting reports whether an item conflicts with the profile.
func conflicting(i *migratev1.Item) bool {
	return i.GetState() == migratev1.State_STATE_DIFFERS || i.GetAgain() == migratev1.Again_AGAIN_EDITED
}

// itemState describes what the import does with an item, or why the item is skipped.
func itemState(i *migratev1.Item) (string, style.Tone) {
	switch {
	case i.GetState() == migratev1.State_STATE_REFUSED:
		return kit.T("Cannot be imported"), style.Danger
	case i.GetComes() && conflicting(i):
		return settleWords(i.GetSettle()), style.Success
	case i.GetComes():
		return kit.T("Will be imported"), style.Success
	case i.GetAgain() == migratev1.Again_AGAIN_UNCHANGED:
		return kit.T("Unchanged"), style.Neutral
	case i.GetState() == migratev1.State_STATE_SAME:
		return kit.T("Already here"), style.Neutral
	case conflicting(i):
		return kit.T("Conflict, yours kept"), style.Warning
	case i.GetAsk() != "":
		return kit.T("Needs confirmation"), style.Warning
	case i.GetSecret():
		return kit.T("Secret, left out"), style.Neutral
	}
	return kit.T("Left out"), style.Neutral
}

// settleWords describes a way to settle a conflict.
func settleWords(way string) string {
	switch way {
	case settleKeep:
		return kit.T("Keep yours")
	case settleReplace:
		return kit.T("Replace yours")
	case settleRename:
		return kit.T("Use a new name")
	case settleMerge:
		return kit.T("Merge both")
	}
	return kit.Humanize(way)
}

// itemsTable lists the plan's items, with edit actions for the selected item.
func itemsTable(p *planner, source *migratev1.Source, plan *migratev1.PlanResponse) element.Node {
	kinds := map[string]string{}
	for _, k := range plan.GetKinds() {
		kinds[k.GetId()] = k.GetTitle()
	}
	items := plan.GetItems()
	return lead(kit.Table(kit.TableProps[*migratev1.Item]{
		Label: kit.T("Items"), Items: items, Key: (*migratev1.Item).GetKey, Filter: len(items) > 8, Selected: first(items, (*migratev1.Item).GetKey),
		Empty: kit.T("There is nothing to import from this app."),
		Columns: []kit.Column[*migratev1.Item]{
			{Title: kit.T("Kind"), Width: 18, Quiet: true, Text: func(i *migratev1.Item) string { return kit.Or(kinds[i.GetKind()], i.GetKind()) }},
			{Title: kit.T("Item"), Width: style.Fr(1), Text: (*migratev1.Item).GetTitle},
			{Title: kit.T("Preview"), Width: style.Fr(1), Quiet: true, Text: (*migratev1.Item).GetShown},
			{Title: kit.T("Import"), Width: 21, Text: func(i *migratev1.Item) string { return firstOf(itemState(i)) },
				Tone: func(i *migratev1.Item) style.Tone { return toneOf(itemState(i)) }},
		},
		OnOpen: func(i *migratev1.Item) { p.env.Show(i.GetTitle(), itemFacts(i, source, kinds)) },
		Actions: func(i *migratev1.Item) []kit.Action {
			take := kit.Action{Label: kit.T("Include"), Key: "t", Disabled: i.GetState() == migratev1.State_STATE_REFUSED, Confirm: i.GetAsk(),
				Run: func(ctx context.Context) error {
					return p.edit(ctx, &migratev1.EditRequest{Key: i.GetKey(), Kind: migratev1.EditKind_EDIT_KIND_TAKE})
				}}
			if i.GetComes() {
				take.Label, take.Confirm = kit.T("Leave out"), ""
			}
			return []kit.Action{take,
				{Label: kit.T("Settle the conflict"), Key: "c", Hidden: !conflicting(i), Do: func() { askSettle(p, i) }},
				{Label: kit.T("Turn its part on or off"), Key: "x", Hidden: i.GetOptionId() == "", Run: func(ctx context.Context) error {
					return p.edit(ctx, &migratev1.EditRequest{Key: i.GetKey(), Kind: migratev1.EditKind_EDIT_KIND_PART})
				}},
			}
		},
	}))
}

// askSettle asks how to settle an item's conflict.
func askSettle(p *planner, i *migratev1.Item) {
	ways := append([]string{settleKeep}, i.GetSettles()...)
	if len(ways) == 1 {
		ways = append(ways, settleReplace)
	}
	options := make([]kit.Choice, len(ways))
	for at, way := range ways {
		options[at] = kit.Choice{Value: way, Label: settleWords(way)}
		if way == i.GetSettle() {
			options[at].Badge = kit.T("Chosen")
		}
	}
	p.env.Choose(kit.Choosing{Title: i.GetTitle(), Options: options, Pick: func(ctx context.Context, way string) error {
		return p.edit(ctx, &migratev1.EditRequest{Key: i.GetKey(), Kind: migratev1.EditKind_EDIT_KIND_SETTLE, Settle: way})
	}})
}

// itemFacts shows an item's details.
func itemFacts(i *migratev1.Item, source *migratev1.Source, kinds map[string]string) element.Node {
	words, tone := itemState(i)
	part := i.GetPart()
	for _, o := range source.GetOptions() {
		if o.GetId() == i.GetOptionId() {
			part = strings.TrimSuffix(o.GetTitle()+", "+part, ", ")
		}
	}
	earlier := ""
	if i.GetAgain() != migratev1.Again_AGAIN_UNSPECIFIED {
		earlier = againWords(i.GetAgain())
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Kind"), Value: kit.Or(kinds[i.GetKind()], i.GetKind())},
		kit.Fact{Label: kit.T("Part"), Value: part},
		kit.Fact{Label: kit.T("Preview"), Value: i.GetShown()},
		kit.Fact{Label: kit.T("From"), Value: plain(i.GetFrom())},
		kit.Fact{Label: kit.T("Destination"), Value: plain(i.GetTo())},
		kit.Fact{Label: kit.T("Import"), Value: words, Tone: tone},
		kit.Fact{Label: kit.T("Effect"), Value: i.GetDoes()},
		kit.Fact{Label: kit.T("In the profile"), Value: i.GetHeld()},
		kit.Fact{Label: kit.T("Problem"), Value: i.GetWhy(), Tone: style.Danger},
		kit.Fact{Label: kit.T("Needs confirmation"), Value: i.GetAsk(), Tone: style.Warning},
		kit.Fact{Label: kit.T("Last import"), Value: earlier},
		kit.Fact{Label: kit.T("Note"), Value: i.GetNote()},
		kit.Fact{Label: kit.T("Secret"), Value: yesNo(i.GetSecret())},
		kit.Fact{Label: kit.T("Key in the plan"), Value: i.GetKey()},
	)
}

// againWords describes what has changed about an item since its last import.
func againWords(a migratev1.Again) string {
	switch a {
	case migratev1.Again_AGAIN_UNCHANGED:
		return kit.T("It was imported before, and nothing has changed since.")
	case migratev1.Again_AGAIN_CHANGED:
		return kit.T("It was imported before, and the app has changed it since.")
	case migratev1.Again_AGAIN_EDITED:
		return kit.T("It was imported before, and both you and the app have changed it since.")
	case migratev1.Again_AGAIN_DROPPED:
		return kit.T("You left it out.")
	}
	return kit.Enum(a)
}

// takes reports whether an import includes a part. It follows the same rules as the server.
func takes(source *migratev1.Source, a *migratev1.Ask, o *migratev1.Option) bool {
	switch {
	case slices.Contains(a.GetWithout(), o.GetId()):
		return false
	case slices.Contains(a.GetWith(), o.GetId()):
		return true
	}
	for _, preset := range source.GetPresets() {
		if a.GetPreset() != "" && preset.GetName() == a.GetPreset() {
			return slices.Contains(preset.GetOptions(), o.GetId())
		}
	}
	return !o.GetOff()
}

// partsTable lists the app's parts, which can be turned on and off.
func partsTable(p *planner, source *migratev1.Source, a *migratev1.Ask, plan *migratev1.PlanResponse) element.Node {
	found := map[string]int{}
	for _, i := range plan.GetItems() {
		found[i.GetOptionId()]++
	}
	flip := func(ctx context.Context, o *migratev1.Option) error {
		return p.edit(ctx, &migratev1.EditRequest{Kind: migratev1.EditKind_EDIT_KIND_PART, Option: o.GetId()})
	}
	all := source.GetOptions()
	return lead(kit.Table(kit.TableProps[*migratev1.Option]{
		Label: kit.T("Parts"), Items: all, Key: (*migratev1.Option).GetId, Selected: first(all, (*migratev1.Option).GetId),
		Empty: kit.T("This app has no parts to choose from."), Filter: len(all) > 8,
		Columns: []kit.Column[*migratev1.Option]{
			{Title: kit.T("Import"), Width: 9, Text: func(o *migratev1.Option) string { return yesNo(takes(source, a, o)) },
				Tone: func(o *migratev1.Option) style.Tone {
					if takes(source, a, o) {
						return style.Success
					}
					return style.Neutral
				}},
			{Title: kit.T("Part"), Width: style.Fr(2), Text: (*migratev1.Option).GetTitle},
			{Title: kit.T("Items"), Width: 8, Align: style.End, Text: func(o *migratev1.Option) string { return kit.Number(found[o.GetId()]) }},
			{Title: kit.T("Description"), Width: style.Fr(3), Quiet: true, Text: func(o *migratev1.Option) string {
				if o.GetKeys() && !a.GetKeys() {
					return o.GetAbout() + ". " + kit.T("Turn on \"Import keys and passwords\" to import it.")
				}
				return o.GetAbout()
			}},
		},
		OnOpen: func(o *migratev1.Option) {
			p.env.Go(o.GetTitle(), func(ctx context.Context) error { return flip(ctx, o) })
		},
		Actions: func(o *migratev1.Option) []kit.Action {
			label := kit.T("Turn it on")
			if takes(source, a, o) {
				label = kit.T("Turn it off")
			}
			return []kit.Action{{Label: label, Key: "t", Run: func(ctx context.Context) error { return flip(ctx, o) }}}
		},
	}))
}

// partNames returns the names that group the plan's items, such as the bot names in an export.
func partNames(plan *migratev1.PlanResponse) []string {
	names := map[string]bool{}
	for _, i := range plan.GetItems() {
		if i.GetPart() != "" {
			names[i.GetPart()] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}
