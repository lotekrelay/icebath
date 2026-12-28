package profiles

import (
	"context"
	"sort"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	languagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1/languagesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// settingLanguage is the key for a profile's language setting.
const settingLanguage = "language.use"

// languages returns the client for the server's language service.
func languages(env *kit.Env) languagesv1connect.LanguageServiceClient {
	return languagesv1connect.NewLanguageServiceClient(env.Conn())
}

// speak changes the window's language to id and confirms it in a toast. An empty id means the profile's language.
func speak(ctx context.Context, env *kit.Env, id string) error {
	picked, err := env.SpeakIn(ctx, id)
	if err != nil {
		return err
	}
	env.Notify(style.Success, kit.T("This window uses %s", kit.Or(picked.Language.GetEndonym(), picked.ID)), pickedBy(picked.By))
	return nil
}

// pickedBy explains why the window uses its language.
func pickedBy(by string) string {
	switch by {
	case icebath.PickedOwn:
		return kit.T("You chose it for this window.")
	case icebath.PickedProfile:
		return kit.T("It is set in the profile's settings.")
	case icebath.PickedComputer:
		return kit.T("It is one of this computer's languages.")
	case icebath.PickedEnglish:
		return kit.T("No other language was chosen or found.")
	}
	return ""
}

// languageView is the table of languages available in the profile.
var languageView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	selected, setSelected := state.UseState(c, "")
	session := kit.UseSession(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*languagesv1.ListResponse, error) {
		return languages(env).List(ctx, &languagesv1.ListRequest{})
	})
	picked := kit.UseQuery(c, func(ctx context.Context) (*languagesv1.PickResponse, error) {
		return languages(env).Pick(ctx, &languagesv1.PickRequest{Own: env.OwnLanguage(), Computer: icebath.ComputerLanguages()})
	})
	// The argument is a language in any form that the server understands.
	asked := kit.UseQuery(c, func(ctx context.Context) (*languagesv1.ResolveResponse, error) {
		if arg == "" || strings.EqualFold(arg, "auto") || strings.EqualFold(arg, "automatic") {
			return nil, nil
		}
		return languages(env).Resolve(ctx, &languagesv1.ResolveRequest{Value: arg})
	}, arg)
	now := kit.Or(selected, asked.Value.GetId(), picked.Value.GetId())
	find := func() {
		env.Prompt(kit.Prompt{
			Title: kit.T("Find a language"), Label: kit.T("Language"), Placeholder: "pt_BR.UTF-8", Yes: kit.T("Find"),
			Hint: kit.T("A name, a tag or a locale, such as German, de-AT or pt_BR.UTF-8."),
			Submit: func(ctx context.Context, text string) error {
				r, err := languages(env).Resolve(ctx, &languagesv1.ResolveRequest{Value: text})
				switch {
				case err != nil:
					return err
				case r.GetId() == "":
					env.Notify(style.Warning, kit.T("No language found"), kit.T("The profile has no language that matches \"%s\".", text))
				default:
					setSelected(r.GetId())
					env.Notify(style.Success, kit.T("Language found"), kit.T("\"%s\" matches the language %s.", text, r.GetId()))
				}
				return nil
			},
		})
	}
	reload := func() {
		listed.Reload()
		picked.Reload()
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("A window uses the language you choose for it. Otherwise it uses the profile's language, " +
			"or this computer's language if the profile does not set any."),
		Actions: []kit.Action{
			{Label: kit.T("Use the profile's language"), Key: "p", Run: func(ctx context.Context) error { return speak(ctx, env, "") }},
			{Label: kit.T("Find a language"), Key: "f", Do: find},
			{Label: kit.T("Language settings"), Key: "g", Do: func() { env.Open(kit.SettingsView, "language") }},
			{Label: kit.T("Reload"), Key: "r", Do: reload},
		},
	}, kit.Load(listed, func(r *languagesv1.ListResponse) element.Node {
		var said, unknown element.Node
		if p := picked.Value; p != nil {
			said = kit.Banner(style.Primary, joined(kit.T("This window uses %s.", kit.Or(p.GetLanguage().GetEndonym(), p.GetId())), pickedBy(p.GetBy())))
		}
		if asked.Loaded && asked.Value.GetId() == "" {
			unknown = kit.Banner(style.Warning, kit.T("The profile has no language that matches \"%s\".", arg))
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, said, unknown,
			component.Responsive(component.Props{Key: "languages", Style: kit.Fill}, func(size style.Size) element.Node {
				columns := []kit.Column[*languagesv1.Language]{
					{Title: kit.T("Language"), Width: style.Fr(2), Text: (*languagesv1.Language).GetEndonym},
					{Title: kit.T("In English"), Width: style.Fr(2), Text: (*languagesv1.Language).GetEnglish},
					{Title: kit.T("ID"), Width: 9, Text: (*languagesv1.Language).GetId},
					{Title: kit.T("Translated"), Width: 13, Align: style.End, Text: coverage},
					{Title: kit.T("Used by"), Width: 17, Tone: func(*languagesv1.Language) style.Tone { return style.Primary },
						Text: func(l *languagesv1.Language) string {
							var by []string
							if l.GetId() == kit.Or(picked.Value.GetId(), r.GetSpeaking()) {
								by = append(by, kit.T("Window"))
							}
							if l.GetId() == r.GetChosen() {
								by = append(by, kit.T("Profile"))
							}
							return strings.Join(by, ", ")
						}},
				}
				if size.W >= 96 {
					columns = append(columns, kit.Column[*languagesv1.Language]{Title: kit.T("Sources"), Width: style.Fr(2), Quiet: true,
						Text: func(l *languagesv1.Language) string { return strings.Join(l.GetSources(), ", ") }})
				}
				return kit.Table(kit.TableProps[*languagesv1.Language]{
					Label: kit.T("Languages"), Items: r.GetLanguages(), Key: (*languagesv1.Language).GetId, Columns: columns, Filter: true,
					Selected: state.Bind(now, setSelected),
					OnOpen:   func(l *languagesv1.Language) { env.Push(l.GetEndonym(), catalogView(l.GetId())) },
					Actions: func(l *languagesv1.Language) []kit.Action {
						return []kit.Action{
							{Label: kit.T("Use in this window"), Key: "s", Primary: true, Run: func(ctx context.Context) error { return speak(ctx, env, l.GetId()) }},
							{Label: kit.T("Use for the profile"), Key: "u", Disabled: l.GetId() == r.GetChosen(), Run: func(ctx context.Context) error {
								return useForProfile(ctx, env, l.GetId(), l.GetEndonym(), reload)
							}},
							{Label: kit.T("Clear for the profile"), Key: "c", Hidden: l.GetId() != r.GetChosen(), Run: func(ctx context.Context) error {
								return useForProfile(ctx, env, "", "", reload)
							}},
							{Label: kit.T("Use in this session"), Key: "e", Hidden: session.ID == "",
								Do: func() { env.RunCommand("/language " + l.GetId()) }},
							{Label: kit.T("Translations"), Key: "w", Do: func() { env.Push(l.GetEndonym(), catalogView(l.GetId())) }},
							exportWords(env, l),
						}
					},
				})
			}))
	}))
})

// useForProfile saves the profile's language. An empty id clears it.
func useForProfile(ctx context.Context, env *kit.Env, id, name string, done func()) error {
	value := icebath.SettingValue{Key: settingLanguage}
	if id != "" {
		value.Value = id
	}
	if _, err := env.Client.SaveSettings(ctx, icebath.SettingsSave{Values: []icebath.SettingValue{value}}); err != nil {
		return err
	}
	if id == "" {
		env.Done(kit.T("The profile's language is cleared"))
	} else {
		env.Done(kit.T("The profile uses %s", name))
	}
	done()
	return nil
}

// coverage returns the percentage of icebath's texts that a language translates.
func coverage(l *languagesv1.Language) string {
	if l.GetTexts() == 0 {
		return "-"
	}
	return kit.T("%d%%", int(l.GetSaid())*100/int(l.GetTexts()))
}

// exportWords returns the action that writes a language's untranslated texts to a file for a translator.
func exportWords(env *kit.Env, l *languagesv1.Language) kit.Action {
	return kit.Action{Label: kit.T("Export untranslated"), Key: "x", Disabled: l.GetId() == "en", Run: func(ctx context.Context) error {
		r, err := languages(env).Export(ctx, &languagesv1.ExportRequest{Language: l.GetId()})
		if err != nil {
			return err
		}
		env.Show(kit.T("Untranslated texts: %s", l.GetEndonym()), component.Col(component.Props{Gap: 1},
			component.Text(kit.N(r.GetTexts(), "%d text has no translation yet. It is in this file on the server's computer:",
				"%d texts have no translation yet. They are in this file on the server's computer:", r.GetTexts())),
			component.Text(r.GetPath()),
			kit.Quiet(kit.T("Fill in the translations there and save the file under another name in the same folder.")),
			kit.Buttons(kit.Action{Label: kit.T("Copy the path"), Primary: true, Do: func() { env.Copy(r.GetPath()) }})))
		return nil
	}}
}

// catalogView shows every text that a language translates.
var catalogView = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*languagesv1.CatalogResponse, error) {
		return languages(env).Catalog(ctx, &languagesv1.CatalogRequest{Language: id})
	}, id)
	l := read.Value.GetLanguage()
	about := ""
	if l != nil {
		about = kit.T("%s has translations for %s out of %s texts.", l.GetEndonym(), kit.Number(l.GetSaid()), kit.Number(l.GetTexts()))
		if l.GetRtl() {
			about = joined(about, kit.T("It is written from right to left."))
		}
		if len(l.GetSources()) > 0 {
			about = joined(about, kit.T("The translations come from: %s.", kit.Language().List(l.GetSources()...)))
		}
	}
	actions := []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: read.Reload}}
	if l != nil {
		actions = append([]kit.Action{
			{Label: kit.T("Use in this window"), Key: "s", Primary: true, Run: func(ctx context.Context) error { return speak(ctx, env, id) }},
			exportWords(env, l),
		}, actions...)
	}
	return kit.Body(kit.BodyProps{About: about, Actions: actions}, kit.Load(read, func(r *languagesv1.CatalogResponse) element.Node {
		return kit.Table(kit.TableProps[*languagesv1.Entry]{
			Label: kit.T("Translations"), Items: r.GetEntries(), Key: (*languagesv1.Entry).GetKey, Filter: true,
			Empty: kit.T("There is no catalog for this language. The original texts in icebath are in English."),
			Columns: []kit.Column[*languagesv1.Entry]{
				{Title: kit.T("English"), Width: style.Fr(1), Text: (*languagesv1.Entry).GetKey},
				{Title: kit.T("Translation"), Width: style.Fr(1), Text: translation},
			},
			OnOpen: func(e *languagesv1.Entry) {
				facts := []kit.Fact{{Label: kit.T("English"), Value: e.GetKey()}, {Label: kit.T("Translation"), Value: e.GetText()}}
				for _, form := range forms(e) {
					facts = append(facts, kit.Fact{Label: formWord(form), Value: e.GetForms()[form]})
				}
				env.Show(kit.T("Translation"), kit.Facts(facts...))
			},
		})
	}))
})

// translation returns an entry's translated text, with all its plural forms.
func translation(e *languagesv1.Entry) string {
	if len(e.GetForms()) == 0 {
		return e.GetText()
	}
	var all []string
	for _, form := range forms(e) {
		all = append(all, e.GetForms()[form])
	}
	return strings.Join(all, " / ")
}

// forms returns the names of an entry's plural forms in a stable order.
func forms(e *languagesv1.Entry) []string {
	all := make([]string, 0, len(e.GetForms()))
	for name := range e.GetForms() {
		all = append(all, name)
	}
	sort.Strings(all)
	return all
}

// formWord returns the label for a plural form.
func formWord(form string) string {
	switch form {
	case "zero":
		return kit.T("For zero")
	case "one":
		return kit.T("For one")
	case "two":
		return kit.T("For two")
	case "few":
		return kit.T("For a few")
	case "many":
		return kit.T("For many")
	case "other":
		return kit.T("For any other number")
	}
	return kit.Humanize(form)
}
