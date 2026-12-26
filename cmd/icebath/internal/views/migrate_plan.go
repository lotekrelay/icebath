package views

import (
	"cmp"
	"context"
	"slices"
	"strings"

	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/proto"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	migratev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/migrate/v1/migratev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// migratePlanKey keys the row for the import as a whole. No item key starts with a colon.
const migratePlanKey = ":plan"

// migratePlanProps configure an import's plan.
type migratePlanProps struct {
	// planning is the import to plan
	planning *migratePlanning
	// close goes back to the list of apps, and imported hears that the import ran
	close    func()
	imported func()
}

// migratePlanRow is a row in an import's plan: an item, or the import as a whole when item is nil.
type migratePlanRow struct {
	// item is the item the row shows
	item *migratev1.Item
}

// migratePlan shows an import's plan item by item before anything is written, lets the user choose what to take and how to settle
// each conflict, and runs the import with live progress.
var migratePlan = m.Component(func(c *m.Ctx, p migratePlanProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	source := p.planning.source
	ask, setAsk := m.UseState(c, p.planning.ask)
	turn, setTurn := m.UseUpdater(c, 0)
	edited, setEdited := m.UseState(c, (*migratev1.PlanResponse)(nil))
	pending := m.UseRef(c, p.planning.edits)
	planned := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*migratev1.PlanResponse, error) {
		return migratev1connect.NewMigrateServiceClient(conn).Plan(ctx, &migratev1.PlanRequest{Ask: ask})
	}, nil, turn)

	plan := planned.Value
	if edited != nil {
		plan = edited
	}
	title := cmp.Or(plan.GetTitle(), source.GetTitle(), source.GetName())
	kinds := map[string]string{}
	for _, kind := range plan.GetKinds() {
		kinds[kind.GetId()] = cmp.Or(kind.GetTitle(), kind.GetId())
	}
	options := map[string]string{}
	for _, option := range source.GetOptions() {
		options[option.GetId()] = cmp.Or(option.GetTitle(), option.GetId())
	}
	comes := 0
	for _, item := range plan.GetItems() {
		if item.GetComes() {
			comes++
		}
	}
	total := len(plan.GetItems())

	replan := func(next *migratev1.Ask) {
		setAsk(next)
		setEdited(nil)
		setTurn(func(n int) int { return n + 1 })
	}
	// took keeps what an edit made of the plan, and says what it changed.
	took := func(answer *migratev1.EditResponse) {
		setAsk(answer.GetAsk())
		setEdited(answer.GetPlan())
		if said := strings.TrimSpace(answer.GetSaid()); said != "" {
			app.Notify(core.Note{Tone: core.ToneInfo, Title: w.As("noun", "Import"), Text: said, Key: "migrate-edit"})
		}
	}
	edit := func(kind migratev1.EditKind, key, option, settle string) {
		current := ask
		run.Do(w.T("Import plan"), func(ctx context.Context, conn core.Conn) error {
			answer, err := migratev1connect.NewMigrateServiceClient(conn).Edit(ctx, &migratev1.EditRequest{Ask: current, Key: key, Kind: kind,
				Option: option, Settle: settle})
			if err != nil {
				return err
			}
			took(answer)
			return nil
		})
	}
	// settle offers the ways an item's conflict with the profile settles, keeping the profile's value first.
	settle := func(item *migratev1.Item) {
		ways := append([]string{"keep"}, item.GetSettles()...)
		if len(item.GetSettles()) == 0 {
			ways = append(ways, "replace")
		}
		choices := make([]kit.Option, 0, len(ways))
		for _, way := range ways {
			choices = append(choices, kit.Option{Value: way, Title: migrateSettleWord(w, way)})
		}
		key, current, now := item.GetKey(), ask, cmp.Or(item.GetSettle(), "keep")
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Settle %s", kit.OneLine(item.GetTitle())), Options: choices, Current: now, Close: close,
				Submit: func(_ context.Context, way string) error {
					answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*migratev1.EditResponse, error) {
						return migratev1connect.NewMigrateServiceClient(conn).Edit(ctx, &migratev1.EditRequest{Ask: current, Key: key,
							Kind: migratev1.EditKind_EDIT_KIND_SETTLE, Settle: way})
					})
					if err != nil {
						return err
					}
					took(answer)
					return nil
				}})
		})
	}
	apply := func(anyway bool) {
		current, digest := ask, plan.GetDigest()
		migrateRun(nav, w, w.T("Importing from %s", title), anyway, p.imported,
			func(ctx context.Context, service migratev1connect.MigrateServiceClient, anyway bool) (migrateReceive, func() error, error) {
				next := proto.CloneOf(current)
				next.Anyway = anyway
				stream, err := service.Apply(ctx, &migratev1.ApplyRequest{Ask: next, Digest: digest})
				return stream.Receive, stream.Close, err
			})
	}
	importIt := func() {
		profile := cmp.Or(plan.GetProfile(), w.T("this profile"))
		detail := w.N(comes, "%d item goes into %s.", "%d items go into %s.", comes, profile)
		if plan.GetMade() {
			detail = w.N(comes, "%d item goes into %s, a new profile.", "%d items go into %s, a new profile.", comes, profile)
		}
		about := w.T("icebath takes a snapshot of every profile first, so the import can be undone.")
		action, anyway := w.As("verb", "Import"), ask.GetAnyway()
		if running := plan.GetRunning(); len(running) > 0 {
			about = w.T("%s is running: %s. It may change its files while icebath reads them. %s", title, w.List(running...), about)
			action, anyway = w.T("Import anyway"), true
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Import from %s?", title), Detail: detail, About: about, Action: action, Close: close,
				Run: func(context.Context) error {
					apply(anyway)
					return nil
				}})
		})
	}
	keys := func() {
		next := proto.CloneOf(ask)
		next.Keys = !ask.GetKeys()
		replan(next)
	}
	settings := func() {
		fields := migrateFields(w, source, ask, plan)
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Change the import from %s", title), Action: w.T("Update plan"), Close: close, Fields: fields,
				About: w.T("These settings shape the whole import. You can still include or exclude individual items afterward."),
				Submit: func(ctx context.Context, values map[string]string) error {
					next := migrateAsk(source, ask, values)
					for _, option := range source.GetOptions() {
						id := option.GetId()
						want := values["option:"+id] == "true"
						if migrateTaking(source, next, id) == want {
							continue
						}
						answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*migratev1.EditResponse, error) {
							return migratev1connect.NewMigrateServiceClient(conn).Edit(ctx, &migratev1.EditRequest{Ask: next, Option: id,
								Kind: migratev1.EditKind_EDIT_KIND_PART})
						})
						if err != nil {
							return err
						}
						next = answer.GetAsk()
					}
					replan(next)
					return nil
				}})
		})
	}

	// The item edits the opening words asked for apply once the first plan was read.
	m.UseEffect(c, func() m.Cleanup {
		if !planned.Ready || len(pending.Current) == 0 {
			return nil
		}
		edits := pending.Current
		pending.Current = nil
		current, items := ask, plan.GetItems()
		run.Do(w.T("Import plan"), func(ctx context.Context, conn core.Conn) error {
			service := migratev1connect.NewMigrateServiceClient(conn)
			var last *migratev1.PlanResponse
			for _, change := range edits {
				at := slices.IndexFunc(items, func(item *migratev1.Item) bool { return item.GetKey() == change.key })
				if change.kind == migratev1.EditKind_EDIT_KIND_TAKE && at >= 0 && items[at].GetComes() == change.take {
					continue
				}
				answer, err := service.Edit(ctx, &migratev1.EditRequest{Ask: current, Key: change.key, Kind: change.kind, Settle: change.settle})
				if err != nil {
					return err
				}
				current, items, last = answer.GetAsk(), answer.GetPlan().GetItems(), answer.GetPlan()
			}
			if last != nil {
				setAsk(current)
				setEdited(last)
			}
			return nil
		})
		return nil
	}, planned.Ready)

	rows := []migratePlanRow{}
	if planned.Ready {
		rows = append(rows, migratePlanRow{})
		for _, item := range plan.GetItems() {
			rows = append(rows, migratePlanRow{item: item})
		}
	}
	busy := off(run.Busy, w.T("The plan is changing."))
	importing := kit.Action{Key: "i", Also: []string{"enter"}, Title: w.T("import"), Main: true, Run: importIt,
		Off: cmp.Or(busy, off(!planned.Ready, w.T("The plan is still being made.")), off(comes == 0, w.T("Take at least one item first.")))}
	page := kit.PageProps{
		Title: w.T("Import from %s", title), Close: p.close, Busy: run.Busy || planned.Loading,
		Note: w.T("%d of %d items", comes, total),
		Actions: []kit.Action{
			// Enter imports from the row for the whole import, which has no actions itself, and i imports from any row.
			importing,
			{Key: "e", Title: w.T("edit import"), Run: settings, Off: busy},
			{Key: "K", Title: map[bool]string{true: w.T("leave keys out"), false: w.T("take keys")}[ask.GetKeys()], Run: keys, Off: busy},
			{Key: "R", Title: w.T("refresh"), Run: func() {
				setEdited(nil)
				planned.Reload()
			}},
		},
	}
	if !planned.Ready {
		page.Note = ""
	}

	return kit.Browse(kit.BrowseProps[migratePlanRow]{
		Page: page, ID: "migrate-plan", Items: rows, Wide: true, Choose: migratePlanKey,
		Empty: kit.EmptyProps{Loading: !planned.Ready && planned.Problem == "", Problem: planned.Problem, Title: w.T("Nothing to import"),
			Action: &kit.Action{Title: w.T("back to the apps"), Run: p.close}},
		Row: func(row migratePlanRow) kit.Row {
			if row.item == nil {
				tone := core.ToneGood
				if len(plan.GetRunning()) > 0 {
					tone = core.ToneWarn
				}
				return kit.Row{Key: migratePlanKey, Title: w.T("This import"), Tone: tone,
					Note: w.T("%d of %d items go into %s", comes, total, cmp.Or(plan.GetProfile(), w.T("this profile")))}
			}
			item := row.item
			word, tone := migrateItemWord(w, item)
			return kit.Row{Key: item.GetKey(), Title: kit.OneLine(cmp.Or(item.GetTitle(), item.GetKey())),
				Note: kit.OneLine(cmp.Or(item.GetDoes(), item.GetShown(), item.GetFrom())), Badge: word, Tone: tone, Dim: !item.GetComes(),
				Group: cmp.Or(kinds[item.GetKind()], item.GetKind()), Find: item.GetKey() + " " + item.GetFrom() + " " + item.GetPart()}
		},
		Detail: func(row migratePlanRow) m.Node {
			if row.item == nil {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					migratePlanDetail(th, w, source, ask, plan, comes, total), kit.Buttons("migrate-import", importing))
			}
			return migrateItemDetail(th, w, row.item, kinds, options)
		},
		Actions: func(row migratePlanRow) []kit.Action {
			if row.item == nil {
				return nil
			}
			item := row.item
			key := item.GetKey()
			refused := item.GetState() == migratev1.State_STATE_REFUSED
			conflict := item.GetState() == migratev1.State_STATE_DIFFERS || item.GetAgain() == migratev1.Again_AGAIN_EDITED
			same := item.GetState() == migratev1.State_STATE_SAME && item.GetAgain() != migratev1.Again_AGAIN_EDITED
			cannot := cmp.Or(busy, off(refused, cmp.Or(item.GetWhy(), w.T("This item cannot be imported."))),
				off(same && !item.GetComes(), w.T("The profile has this item already, the same way the source has it.")))
			take := kit.Action{Key: "space", Title: w.T("take"), Run: func() { edit(migratev1.EditKind_EDIT_KIND_TAKE, key, "", "") }, Off: cannot}
			if item.GetComes() {
				take.Title = w.T("leave out")
			}
			// Enter takes the item or leaves it out, the same thing space does, unless the item conflicts with the profile, where enter
			// settles the conflict.
			acts := []kit.Action{take}
			if conflict {
				acts = []kit.Action{{Key: "enter", Title: w.T("settle"), Main: true, Run: func() { settle(item) },
					Off: cmp.Or(busy, off(refused, cmp.Or(item.GetWhy(), w.T("This item cannot be imported."))))}, take}
			} else {
				acts[0].Key, acts[0].Also, acts[0].Main = "enter", []string{"space"}, true
			}
			option := item.GetOptionId()
			partTitle := w.T("take its part")
			if migrateTaking(source, ask, option) {
				partTitle = w.T("leave its part out")
			}
			shown := item.GetShown()
			return append(acts,
				kit.Action{Key: "p", Title: partTitle, Run: func() { edit(migratev1.EditKind_EDIT_KIND_PART, key, "", "") },
					Off: cmp.Or(busy, off(option == "", w.T("This item belongs to no part that turns on or off.")))},
				kit.Action{Key: "c", Title: w.T("copy"), Run: func() { clip.Copy(shown) }, Off: off(shown == "", w.T("This item has no value to copy."))},
			)
		},
	})
})

// migrateFields returns the settings form of an import: where it reads, the preset, keys, how conflicts settle by default, the
// profile it goes into, the values the app asks for, the parts of a multi-part export, and every option.
func migrateFields(w *lang.Language, source *migratev1.Source, ask *migratev1.Ask, plan *migratev1.PlanResponse) []kit.Field {
	var fields []kit.Field
	if ask.GetText() == "" {
		var found []string
		for _, place := range source.GetPlaces() {
			found = append(found, kit.Tilde(place.GetPath()))
		}
		help := w.T("Leave it blank to read the first setup icebath found.")
		if len(found) > 0 {
			help = w.T("Found here: %s. Leave it blank to read the first one.", strings.Join(found, ", "))
		}
		fields = append(fields, kit.Field{Key: "place", Label: w.T("Folder"), Value: ask.GetPlace(), Hint: kit.Tilde(plan.GetPlace().GetPath()),
			Help: help})
	}
	if presets := source.GetPresets(); len(presets) > 0 {
		choices := []kit.Option{{Value: "", Title: w.T("No preset")}}
		for _, preset := range presets {
			choices = append(choices, kit.Option{Value: preset.GetName(), Title: cmp.Or(preset.GetTitle(), preset.GetName()),
				About: strings.Join(preset.GetOptions(), ", ")})
		}
		fields = append(fields, kit.Field{Key: "preset", Label: w.T("Preset"), Kind: kit.FieldChoice, Value: ask.GetPreset(), Options: choices})
	}
	fields = append(fields,
		kit.Field{Key: "keys", Label: w.T("Take keys, tokens and passwords"), Kind: kit.FieldToggle, Value: migrateBool(ask.GetKeys()),
			Help: w.T("They go into the profile's .env file.")},
		kit.Field{Key: "settle", Label: w.T("When the profile has an item already"), Kind: kit.FieldChoice, Value: cmp.Or(ask.GetSettle(), "keep"),
			Options: []kit.Option{
				{Value: "keep", Title: w.T("Keep yours")},
				{Value: "replace", Title: w.T("Replace it with the imported one")},
				{Value: "rename", Title: w.T("Import it under a new name")},
			}},
		kit.Field{Key: "into", Label: w.T("Profile to import into"), Value: ask.GetInto(), Hint: plan.GetProfile(),
			Help: w.T("Leave it blank for this profile. A profile that does not exist yet is made for the import.")},
	)
	for _, field := range source.GetFields() {
		hint := ""
		if field.GetFolder() {
			hint = w.T("A folder on the server host")
		}
		fields = append(fields, kit.Field{Key: "value:" + field.GetName(), Label: cmp.Or(field.GetTitle(), field.GetName()), Help: field.GetAbout(),
			Hint: hint, Value: ask.GetValues()[field.GetName()]})
	}
	var parts []string
	for _, item := range plan.GetItems() {
		if part := item.GetPart(); part != "" && !slices.Contains(parts, part) {
			parts = append(parts, part)
		}
	}
	if len(parts) > 0 {
		fields = append(fields, kit.Field{Key: "parts", Label: w.T("Only these parts"), Value: strings.Join(ask.GetParts(), ", "),
			Help: w.T("This export has %s. Leave it blank to take every part.", strings.Join(parts, ", "))})
	}
	for _, option := range source.GetOptions() {
		help := programsSentence(kit.OneLine(option.GetAbout()))
		if option.GetKeys() {
			help = strings.TrimSpace(help + " " + w.T("It brings keys, which come only when keys are taken."))
		}
		fields = append(fields, kit.Field{Key: "option:" + option.GetId(), Label: cmp.Or(option.GetTitle(), option.GetId()), Kind: kit.FieldToggle,
			Value: migrateBool(migrateTaking(source, ask, option.GetId())), Help: help})
	}
	return fields
}

// migrateAsk returns a copy of ask with the values of the settings form, all but the options, which change by edits.
func migrateAsk(source *migratev1.Source, ask *migratev1.Ask, values map[string]string) *migratev1.Ask {
	next := proto.CloneOf(ask)
	if place, ok := values["place"]; ok {
		next.Place = strings.TrimSpace(place)
	}
	if preset, ok := values["preset"]; ok {
		next.Preset = preset
	}
	next.Keys = values["keys"] == "true"
	next.Settle = values["settle"]
	if next.Settle == "keep" {
		next.Settle = ""
	}
	next.Into = strings.TrimSpace(values["into"])
	for _, field := range source.GetFields() {
		value := strings.TrimSpace(values["value:"+field.GetName()])
		if next.Values == nil {
			next.Values = map[string]string{}
		}
		if value == "" {
			delete(next.Values, field.GetName())
		} else {
			next.Values[field.GetName()] = value
		}
	}
	if parts, ok := values["parts"]; ok {
		next.Parts = nil
		for _, part := range strings.Split(parts, ",") {
			if part = strings.TrimSpace(part); part != "" {
				next.Parts = append(next.Parts, part)
			}
		}
	}
	return next
}

// migrateBool returns the value a toggle field holds for on.
func migrateBool(on bool) string {
	if on {
		return "true"
	}
	return "false"
}

// migratePlanDetail draws the import as a whole: where it reads, where it goes, what it takes, and what the plan says about the app.
func migratePlanDetail(th m.Theme, w *lang.Language, source *migratev1.Source, ask *migratev1.Ask, plan *migratev1.PlanResponse, comes,
	total int) m.Node {
	title := cmp.Or(plan.GetTitle(), source.GetTitle(), source.GetName())
	from := kit.Tilde(plan.GetPlace().GetPath())
	if label := kit.OneLine(plan.GetPlace().GetLabel()); label != "" && from != "" {
		from = w.T("%s: %s", label, from)
	}
	if ask.GetText() != "" {
		from = w.T("A pasted export")
	}
	into := plan.GetProfile()
	if plan.GetMade() {
		into = w.T("%s, a new profile", into)
	}
	keys := w.T("Left out")
	if ask.GetKeys() {
		keys = w.T("Taken")
	}
	preset := ""
	for _, each := range source.GetPresets() {
		if each.GetName() == ask.GetPreset() {
			preset = cmp.Or(each.GetTitle(), each.GetName())
		}
	}
	var taken []string
	for _, option := range source.GetOptions() {
		state := w.T("left out")
		switch {
		case !migrateTaking(source, ask, option.GetId()):
		case option.GetKeys() && !ask.GetKeys():
			state = w.T("taken, but it brings keys, which are left out")
		default:
			state = w.T("taken")
		}
		taken = append(taken, w.T("%s, %s", cmp.Or(option.GetTitle(), option.GetId()), state))
	}
	parts := []m.Node{
		kit.Heading(th, w.T("Import from %s", title), source.GetAbout()),
		kit.Facts([]kit.Fact{
			{Name: w.T("From"), Value: from, Code: ask.GetText() == ""},
			{Name: w.T("Into"), Value: into},
			{Name: w.T("Items"), Value: w.T("%d of %d come in", comes, total)},
			{Name: w.As("credential", "Keys"), Value: keys},
			{Name: w.T("Conflicts"), Value: w.Capital(migrateSettleWord(w, ask.GetSettle()))},
			{Name: w.T("Preset"), Value: preset},
			{Name: w.T("Earlier import"), Value: plan.GetAfter(), Code: true},
		}),
	}
	if running := plan.GetRunning(); len(running) > 0 {
		parts = append(parts, kit.Items(th, core.ToneWarn, w.T("%s is running: %s. It may change its files while icebath reads them.", title,
			w.List(running...))))
	}
	if notes := plan.GetNotes(); len(notes) > 0 {
		parts = append(parts, kit.Part(th, w.T("Notes"), kit.Items(th, core.ToneInfo, notes...)))
	}
	if left := plan.GetLeft(); len(left) > 0 {
		parts = append(parts, kit.Part(th, w.T("Not imported"), kit.Items(th, core.ToneInfo, left...)))
	}
	if len(taken) > 0 {
		parts = append(parts, kit.Part(th, w.T("Parts"), kit.Items(th, core.ToneInfo, taken...)))
	}
	parts = append(parts, kit.Quiet(th, w.T("Nothing is written until you run import. Select an item to include or exclude it.")))
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, parts...)
}

// migrateItemDetail draws one plan item: what it is, where it lands, how it meets the profile, and its value with secrets masked.
func migrateItemDetail(th m.Theme, w *lang.Language, item *migratev1.Item, kinds, options map[string]string) m.Node {
	comes, comesTone := w.T("No"), core.ToneInfo
	if item.GetComes() {
		comes, comesTone = w.T("Yes"), core.ToneGood
	}
	state := map[migratev1.State]string{migratev1.State_STATE_NEW: w.T("New to the profile"),
		migratev1.State_STATE_SAME: w.T("The profile has it the same way"), migratev1.State_STATE_DIFFERS: w.T("The profile has it differently"),
		migratev1.State_STATE_REFUSED: w.T("Cannot be imported")}[item.GetState()]
	conflict := ""
	if item.GetState() == migratev1.State_STATE_DIFFERS || item.GetAgain() == migratev1.Again_AGAIN_EDITED {
		conflict = w.Capital(migrateSettleWord(w, item.GetSettle()))
	}
	secret := ""
	if item.GetSecret() {
		secret = w.T("Yes, masked here")
	}
	parts := []m.Node{
		kit.Heading(th, kit.OneLine(cmp.Or(item.GetTitle(), item.GetKey())), item.GetFrom()),
		kit.Facts([]kit.Fact{
			{Name: w.T("Comes in"), Value: comes, Tone: comesTone},
			{Name: w.T("Kind"), Value: cmp.Or(kinds[item.GetKind()], item.GetKind())},
			{Name: w.T("Option"), Value: options[item.GetOptionId()]},
			{Name: w.T("Export part"), Value: item.GetPart()},
			{Name: w.T("State"), Value: state},
			{Name: w.T("Does"), Value: item.GetDoes()},
			{Name: w.T("In the profile"), Value: item.GetHeld()},
			{Name: w.T("Lands at"), Value: kit.Tilde(item.GetTo()), Code: true},
			{Name: w.T("Conflict"), Value: conflict},
			{Name: w.T("Since last import"), Value: migrateAgainWord(w, item.GetAgain())},
			{Name: w.T("Secret"), Value: secret},
			{Name: w.T("Cannot import"), Value: item.GetWhy(), Tone: core.ToneError},
			{Name: w.T("Confirm first"), Value: item.GetAsk(), Tone: core.ToneWarn},
			{Name: w.As("identifier", "Key"), Value: item.GetKey(), Code: true},
		}),
		kit.Quiet(th, item.GetNote()),
	}
	if shown := item.GetShown(); shown != "" {
		parts = append(parts, kit.Part(th, w.T("Value"), kit.Block(th, shown)))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, parts...)
}
