package secrets

import (
	"context"

	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// storeProps are the props of storePage.
type storeProps struct {
	desk
	store *secretsv1.Source // The store. Only its name and label have to be set.
	leave func()
}

// storePage is the page about one store: the variables it fills, the results from its last load, and its details.
var storePage = component.New(func(c *state.Ctx, props storeProps) element.Node {
	listed, loadAgain := useSources(c, props.desk)
	d := props.desk.also(listed.Reload)
	return kit.Load(listed, func(r *secretsv1.SourcesResponse) element.Node {
		s := namedStore(r.GetSources(), props.store.GetName())
		if s == nil {
			return kit.Empty(kit.T("There is no secret store called \"%s\".", props.store.GetLabel()),
				kit.Action{Label: kit.T("Back"), Do: props.leave})
		}
		standing := kit.Badge(kit.T("Off"), style.Neutral)
		var fills element.Node
		if s.GetEnabled() {
			standing, fills = kit.Badge(kit.T("On"), style.Success), kit.Toned(stateWords(s, true), stateTone(s))
		}
		var variables []kit.Tab
		if s.GetShape() == mapped {
			variables = append(variables, kit.Tab{ID: "variables", Label: kit.T("Variables"), Content: bindingsTab(bindingsProps{desk: d, store: s})})
		}
		return column(
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Strong(s.GetLabel()), standing, fills),
			toolbar([]kit.Action{
				d.setUp(s), d.turn(s), d.bind(s), d.preview(s), d.check(s), d.saveToken(s), d.forget(s),
				{Label: kit.T("Reload"), Key: "r", Disabled: listed.Pending, Do: loadAgain},
				{Label: kit.T("Open settings"), Key: "g", Do: func() { d.settings(s.GetSection()) }},
				{Label: kit.T("Open the guide"), Key: "o", Hidden: s.GetDocs() == "", Do: func() { d.env.OpenLink(s.GetDocs()) }},
			}),
			troubles(s),
			kit.Tabs("", append(variables,
				kit.Tab{ID: "loaded", Label: kit.T("Last load"), Content: loadedTab(s)},
				kit.Tab{ID: "about", Label: kit.T("About"), Content: aboutTab(s)},
			)...),
		)
	})
})

// troubles shows why a store cannot load, and the warnings from its last load.
func troubles(s *secretsv1.Source) element.Node {
	var why element.Node
	switch {
	case s.GetError() != "":
		why = kit.Banner(style.Danger, joined(s.GetError(), s.GetRemedy()))
	case s.GetEnabled() && s.GetLacks() != "":
		why = kit.Banner(style.Warning, s.GetLacks())
	}
	warned := banners(style.Warning, s.GetWarnings()...)
	if why == nil && warned == nil {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, why, warned)
}

// bindingsProps are the props of bindingsTab.
type bindingsProps struct {
	desk
	store *secretsv1.Source
}

// bindingsTab is the table of variables that a mapped store fills.
var bindingsTab = component.New(func(c *state.Ctx, props bindingsProps) element.Node {
	all := props.store.GetBindings()
	return lead(kit.Table(kit.TableProps[*secretsv1.Binding]{
		Label: kit.T("Variables"), Items: all, Key: (*secretsv1.Binding).GetVariable, Filter: len(all) > 8,
		Selected: useRow(c, all, (*secretsv1.Binding).GetVariable),
		Empty:    joined(kit.T("The store does not fill any variables yet. Use \"Add a variable\" to map your first variable."), props.store.GetFind()),
		Columns: []kit.Column[*secretsv1.Binding]{
			{Title: kit.T("Variable"), Width: style.Fr(2), Text: (*secretsv1.Binding).GetVariable},
			{Title: kit.T("Reference"), Width: style.Fr(3), Text: (*secretsv1.Binding).GetReference},
		},
		Actions: func(b *secretsv1.Binding) []kit.Action { return props.bindingActions(props.store, b) },
	}))
})

// loadedRow is a variable's result from a store's last load.
type loadedRow struct {
	name, did string
	tone      style.Tone
}

// loadedRows returns each variable's result from a store's last load.
func loadedRows(s *secretsv1.Source) []loadedRow {
	var out []loadedRow
	add := func(names []string, did string, tone style.Tone) {
		for _, name := range names {
			out = append(out, loadedRow{name: name, did: did, tone: tone})
		}
	}
	add(s.GetApplied(), kit.T("Set by this store"), style.Success)
	add(s.GetExisting(), kit.T("Kept the value from the shell or the keys file"), style.Neutral)
	add(s.GetClaimed(), kit.T("Set by an earlier store"), style.Neutral)
	add(s.GetProtected(), kit.T("Skipped because it is a store token or icebath manages it"), style.Warning)
	add(s.GetInvalid(), kit.T("Skipped because this is not a valid variable name"), style.Warning)
	return out
}

// loadedTab is the table of results from a store's last load.
func loadedTab(s *secretsv1.Source) element.Node {
	empty := kit.T("The last load did not set any variables.")
	if !s.GetEnabled() {
		empty = kit.T("The store is off, so it does not load anything.")
	}
	rows := loadedRows(s)
	return kit.Table(kit.TableProps[loadedRow]{
		Label: kit.T("Last load"), Items: rows, Filter: len(rows) > 8, Empty: empty,
		Columns: []kit.Column[loadedRow]{
			{Title: kit.T("Variable"), Width: style.Fr(2), Text: func(r loadedRow) string { return r.name }},
			{Title: kit.T("Result"), Width: style.Fr(3), Text: func(r loadedRow) string { return r.did },
				Tone: func(r loadedRow) style.Tone { return r.tone }},
		},
	})
}

// aboutTab shows a store's details.
func aboutTab(s *secretsv1.Source) element.Node {
	facts := []kit.Fact{{Label: kit.T("Loads"), Value: shapeWords(s)}}
	for _, f := range s.GetFacts() {
		facts = append(facts, kit.Fact{Label: f.GetLabel(), Value: f.GetValue()})
	}
	if s.GetTokenEnv() != "" {
		facts = append(facts,
			kit.Fact{Label: kit.T("Token"), Value: tokenWords(s)},
			kit.Fact{Label: kit.T("Token variable"), Value: s.GetTokenEnv()},
			kit.Fact{Label: kit.T("Keys file"), Value: s.GetEnvPath()},
			kit.Fact{Label: kit.T("How to get a token"), Value: s.GetTokenHelp()},
		)
	}
	scheme := s.GetScheme()
	if scheme != "" {
		scheme += "://"
	}
	facts = append(facts,
		kit.Fact{Label: kit.T("References start with"), Value: scheme},
		kit.Fact{Label: kit.T("Example reference"), Value: s.GetExample()},
		kit.Fact{Label: kit.T("Where to find a reference"), Value: s.GetFind()},
		kit.Fact{Label: kit.T("Guide"), Value: s.GetDocs()},
		kit.Fact{Label: kit.T("Settings"), Value: s.GetSection()},
	)
	return scroll(kit.Facts(facts...))
}

// previewProps are the props of previewPage.
type previewProps struct {
	desk
	store *secretsv1.Source
	leave func()
}

// previewPage shows what loading a store does with each variable, and sets the variables when the user asks for it.
var previewPage = component.New(func(c *state.Ctx, props previewProps) element.Node {
	d, s := props.desk, props.store
	set, setSet := state.UseState[*secretsv1.PreviewResponse](c, nil)
	busy, setBusy := state.UseState(c, false)
	loaded := kit.UseQuery(c, func(ctx context.Context) (*secretsv1.PreviewResponse, error) {
		return d.stores().Preview(ctx, &secretsv1.PreviewRequest{Profile: d.profile, Name: s.GetName()})
	}, s.GetName(), d.profile)
	apply := func(ctx context.Context) error {
		setBusy(true)
		defer setBusy(false)
		answer, err := d.stores().Preview(ctx, &secretsv1.PreviewRequest{Profile: d.profile, Name: s.GetName(), Apply: true})
		if err == nil {
			setSet(answer)
			n := changedCount(answer)
			d.done(s.GetLabel(), kit.N(n, "%d variable is set.", "%d variables are set.", n))
		}
		return err
	}
	return column(
		toolbar([]kit.Action{
			{Label: kit.T("Set the variables now"), Key: "s", Primary: true, Disabled: busy || !loaded.Loaded || changedCount(loaded.Value) == 0,
				Confirm: kit.T("Set the %s variables in this profile now, without waiting for the next start?", s.GetLabel()), Run: apply},
			{Label: kit.T("Reload"), Key: "r", Disabled: busy || loaded.Pending, Do: func() {
				setSet(nil)
				loaded.Reload()
			}},
			{Label: kit.T("Close"), Do: props.leave},
		}),
		kit.Load(loaded, func(r *secretsv1.PreviewResponse) element.Node {
			said := kit.T("This is what loading %s will do. Nothing has changed yet.", s.GetLabel())
			if set != nil {
				r, said = set, kit.T("This is what loading %s did.", s.GetLabel())
			}
			return column(kit.Quiet(said), banners(style.Warning, r.GetWarnings()...), outcomes(r, 0))
		}),
	)
})

// changedCount returns how many variables a load sets or has set.
func changedCount(r *secretsv1.PreviewResponse) int {
	n := 0
	for _, o := range r.GetOutcomes() {
		if outcomeTone(o) == style.Success {
			n++
		}
	}
	return n
}

// outcomeTone returns the tone for a variable's outcome.
func outcomeTone(o *secretsv1.Outcome) style.Tone {
	switch o.GetAction() {
	case secretsv1.Action_ACTION_EXPORT, secretsv1.Action_ACTION_OVERRIDE, secretsv1.Action_ACTION_EXPORTED, secretsv1.Action_ACTION_OVERRODE:
		return style.Success
	case secretsv1.Action_ACTION_UNRESOLVED:
		return style.Danger
	case secretsv1.Action_ACTION_SKIP_INVALID:
		return style.Warning
	}
	return style.Neutral
}

// outcomes is the table of load results for each variable. If rows is not zero, it limits the table's height.
func outcomes(r *secretsv1.PreviewResponse, rows int) element.Node {
	all := r.GetOutcomes()
	return kit.Table(kit.TableProps[*secretsv1.Outcome]{
		Label: kit.T("Load results"), Items: all, Key: (*secretsv1.Outcome).GetName, Rows: rows, Filter: len(all) > 8,
		Empty: kit.T("The store does not have any variables to set."),
		Columns: []kit.Column[*secretsv1.Outcome]{
			{Title: kit.T("Variable"), Width: style.Fr(2), Text: (*secretsv1.Outcome).GetName},
			{Title: kit.T("Result"), Width: style.Fr(3), Tone: outcomeTone,
				Text: func(o *secretsv1.Outcome) string { return kit.Or(o.GetSaid(), kit.Enum(o.GetAction())) }},
		},
	})
}
