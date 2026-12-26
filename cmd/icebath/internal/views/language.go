package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	languagesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/languages/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/languages/v1/languagesv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// languageUse is the setting that gives the profile's language, which the language view follows with ConfigService.Watch.
const languageUse = "language.use"

// languageForms are the plural forms a catalog entry may give, in the order a reader expects them.
var languageForms = []string{"zero", "one", "two", "few", "many", "other"}

// languageView lists the languages icebath speaks in the profile and how much of each is translated, and picks the language this
// window, the shown session and the profile speak.
func languageView() View {
	return View{
		Target: "language", Title: "Language", About: "Pick the language icebath speaks, and see how much of each is translated",
		Group: GroupSystem, Words: "translation locale catalog speak words translate",
		Render: func(open Open) m.Node { return languagePage(open) },
	}
}

// languagePage draws every language the profile has, English first, with the share of texts each translates, the language this
// window speaks and why, and the profile's language.
var languagePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	clip := m.UseClipboard(c)
	prefs := m.UseStore(c, app.Prefs)
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	turn, setTurn := m.UseUpdater(c, 0)
	reread := m.UseCallback(c, func() { setTurn(func(n int) int { return n + 1 }) })
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*languagesv1.ListResponse, error) {
		return languagesv1connect.NewLanguageServiceClient(conn).List(ctx, &languagesv1.ListRequest{})
	}, []string{"languages"}, turn)
	picked := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*languagesv1.PickResponse, error) {
		return languagesv1connect.NewLanguageServiceClient(conn).Pick(ctx, &languagesv1.PickRequest{Own: prefs.Language,
			Computer: icebath.ComputerLanguages()})
	}, []string{"languages"}, turn, prefs.Language, w.ID())
	setting := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.Setting, error) {
		answer, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: languageUse})
		return answer.GetSetting(), err
	}, nil, turn)
	aimed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (string, error) {
		value := strings.TrimSpace(open.Argument)
		if value == "" || languageAuto(value) {
			return "", nil
		}
		answer, err := languagesv1connect.NewLanguageServiceClient(conn).Resolve(ctx, &languagesv1.ResolveRequest{Value: value})
		return answer.GetId(), err
	}, nil, open.Argument)

	// Another window, a file edit or this view changes the profile's language: the view reads the languages again.
	m.UseEffect(c, func() m.Cleanup {
		client := app.Client()
		if client == nil || link.Phase != core.Connected {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			seen, known := "", false
			_ = client.FollowSettings(ctx, "", []string{languageUse}, func(changes []icebath.Change) {
				for _, change := range changes {
					if change.Key == languageUse {
						if known && change.JSON != seen {
							reread()
						}
						seen, known = change.JSON, true
					}
				}
			})
		}()
		return cancel
	}, link.Epoch, link.Phase)

	languages := listed.Value.GetLanguages()
	english := ""
	if len(languages) > 0 {
		english = languages[0].GetId()
	}
	chosen := listed.Value.GetChosen()
	window := w.ID()

	// speak makes the window speak id from now on, and keeps it as the choice of the window. An empty id follows the profile again.
	speak := func(id string) {
		run.Do(w.T("Language"), func(ctx context.Context, _ core.Conn) error {
			words, err := app.SetLanguage(ctx, id)
			if err != nil {
				return err
			}
			if id != "" && words.ID() != id && !strings.EqualFold(lang.Normalize(id), words.ID()) {
				return errors.New(words.T("The profile has no catalog for %s, so this window speaks %s.", id, words.Endonym()))
			}
			return nil
		}, reread)
	}
	// profile makes id the profile's language, or lets the profile follow this computer for an empty id.
	profile := func(id string) {
		run.Do(w.T("Language"), func(ctx context.Context, conn core.Conn) error {
			var value any
			if id != "" {
				value = id
			}
			encoded, err := icebath.EncodeValue(value)
			if err != nil {
				return err
			}
			answer, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: languageUse, Value: encoded})
			if err != nil {
				return err
			}
			if note := strings.TrimSpace(answer.GetNote()); note != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Language"), Text: note, Key: "language"})
			}
			return nil
		}, reread)
	}
	// talk makes the shown session speak id, or follow the profile again for an empty id, with the command that does it.
	talk := func(id string) {
		run.Do(w.T("Language"), func(ctx context.Context, _ core.Conn) error {
			answer, err := app.Run(ctx, "/language "+cmp.Or(id, "auto"))
			if err != nil {
				return err
			}
			said := strings.TrimSpace(answer.GetOutput())
			if answer.GetOutcome() != "ran" {
				return errors.New(cmp.Or(said, w.T("The session language did not change.")))
			}
			if said != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Language"), Text: said, Key: "language"})
			}
			return nil
		})
	}
	// follow picks what follows the profile's language again: this window, the shown session, or the profile itself, which then
	// follows this computer.
	follow := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Follow automatically"), Close: close,
				Options: []kit.Option{
					{Value: "window", Title: w.T("This window"), About: w.T("Speaks the profile's language"), Off: prefs.Language == ""},
					{Value: "session", Title: w.T("This session"), About: w.T("Speaks the profile's language"), Off: session == ""},
					{Value: "profile", Title: w.T("The profile"), About: w.T("Speaks this computer's language"),
						Off: chosen == "" || setting.Value.GetLocked() != ""},
				},
				Submit: func(_ context.Context, value string) error {
					switch value {
					case "window":
						speak("")
					case "session":
						talk("")
					case "profile":
						profile("")
					}
					return nil
				}})
		})
	}

	note := w.T("This window speaks %s", w.Endonym())
	if chosen == "" {
		note += " · " + w.T("the profile follows this computer")
	}
	choose := cmp.Or(aimed.Value, window)
	if languageAuto(open.Argument) {
		choose = cmp.Or(chosen, window)
	}
	return m.Box(m.Props{Key: "language:" + choose, Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*languagesv1.Language]{
		Page: kit.PageProps{
			Title: w.T("Language"), Note: note, Close: open.Close, Busy: run.Busy || (listed.Loading && listed.Ready),
			Actions: []kit.Action{
				{Key: "f", Title: w.T("follow automatically"), Run: follow},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(languageUse) }},
			},
		},
		ID: "language", Items: languages, Choose: choose,
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No languages"),
			About: w.T("The server has no languages for this profile.")},
		Row: func(l *languagesv1.Language) kit.Row {
			id := l.GetId()
			row := kit.Row{Key: id, Title: cmp.Or(l.GetEndonym(), l.GetEnglish(), id), Note: languageNote(w, l, english), Plain: true,
				Find: id + " " + l.GetEnglish()}
			switch {
			case id == window && id == chosen:
				row.Badge = w.T("window and profile")
			case id == window:
				row.Badge = w.T("this window")
			case id == chosen:
				row.Badge = w.T("profile")
			}
			return row
		},
		Detail: func(l *languagesv1.Language) m.Node {
			id := l.GetId()
			why, theirs, writing := "", "", ""
			if id == window && picked.Value.GetId() == id {
				why = languageWhy(w, picked.Value.GetBy())
			}
			if id == chosen {
				theirs = languageProfile(w, setting.Value)
			}
			if l.GetRtl() {
				writing = w.T("Right to left")
			}
			called := l.GetEnglish()
			if called == l.GetEndonym() {
				called = ""
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(l.GetEndonym(), id), called),
				kit.Facts([]kit.Fact{
					{Name: w.As("language", "Code"), Value: id, Code: true},
					{Name: w.T("Translated"), Value: languageShare(w, l, english)},
					{Name: w.T("Writing"), Value: writing},
					{Name: w.T("This window"), Value: why},
					{Name: w.T("The profile"), Value: theirs},
				}),
				kit.Part(th, w.T("Catalogs"), kit.Items(th, core.ToneInfo, l.GetSources()...)),
			)
		},
		Actions: func(l *languagesv1.Language) []kit.Action {
			id, name := l.GetId(), cmp.Or(l.GetEndonym(), l.GetId())
			source := off(id == english, w.T("English is the source language, so it has nothing to translate."))
			return []kit.Action{
				{Key: "enter", Title: w.T("use in this window"), Main: true,
					Off: off(prefs.Language == id, w.T("This window speaks it by its own choice already.")),
					Run: func() { speak(id) }},
				{Key: "p", Title: w.T("use for the profile"),
					Off: cmp.Or(setting.Value.GetLocked(), off(chosen == id, w.T("The profile speaks it already."))), Run: func() { profile(id) }},
				{Title: w.T("use in this session"), Off: off(session == "", w.T("Open a session first.")), Run: func() { talk(id) }},
				{Key: "x", Title: w.T("export untranslated"), Off: cmp.Or(source, off(l.GetSaid() >= l.GetTexts(), w.T("Every text is translated."))),
					Run: func() { languageExport(app, run, w, l, link.Reach.Local || link.Reach.Server == "") }},
				{Key: "o", Title: w.T("show translations"), Off: source, Run: func() { languageCatalog(run, nav, w, id, name) }},
				{Key: "c", Title: w.T("copy code"), Run: func() {
					clip.Copy(id)
					app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Language"), Text: w.T("Copied %s.", id), Key: "language-copy"})
				}},
			}
		},
	}))
})

// languageAuto reports whether the view argument asks to follow the profile, the way the command reads auto.
func languageAuto(value string) bool {
	value = strings.TrimSpace(value)
	return strings.EqualFold(value, "auto") || strings.EqualFold(value, "automatic")
}

// languageShare returns how much of a language is translated, as a whole percent that reaches 100 only when every text is.
func languageShare(w *lang.Language, l *languagesv1.Language, english string) string {
	if l.GetId() == english || l.GetTexts() <= 0 {
		return ""
	}
	percent := int(int64(l.GetSaid()) * 100 / int64(l.GetTexts()))
	return w.T("%s of %s texts, %d%%", w.Number(l.GetSaid()), w.Number(l.GetTexts()), percent)
}

// languageNote returns what a language row says beside its name: the English name and how much of the language is translated.
func languageNote(w *lang.Language, l *languagesv1.Language, english string) string {
	if l.GetId() == english {
		return w.T("the source language")
	}
	parts := []string{}
	if name := l.GetEnglish(); name != "" && name != l.GetEndonym() {
		parts = append(parts, name)
	}
	if l.GetTexts() > 0 {
		parts = append(parts, w.T("%d%% translated", int(int64(l.GetSaid())*100/int64(l.GetTexts()))))
	}
	return strings.Join(parts, ", ")
}

// languageWhy says what picked the language this window speaks.
func languageWhy(w *lang.Language, by string) string {
	switch by {
	case icebath.PickedOwn:
		return w.T("Speaks it, as you chose")
	case icebath.PickedProfile:
		return w.T("Speaks it as the profile's language")
	case icebath.PickedComputer:
		return w.T("Speaks it as this computer's language")
	case icebath.PickedEnglish:
		return w.T("Speaks it, since nothing else matched")
	}
	return ""
}

// languageProfile says what makes a language the profile's language.
func languageProfile(w *lang.Language, setting *configv1.Setting) string {
	switch setting.GetSource() {
	case configv1.Source_SOURCE_ENVIRONMENT:
		return w.T("Speaks it, as the environment variable %s sets", setting.GetVariable())
	case configv1.Source_SOURCE_MANAGED:
		return w.T("Speaks it, as your administrator sets")
	}
	return w.T("Speaks it, as its language setting sets")
}

// languageExport writes the texts a language does not translate yet to a file for a translator, and says where it went.
func languageExport(app *core.App, run kit.Run, w *lang.Language, l *languagesv1.Language, here bool) {
	run.Do(w.T("Language"), func(ctx context.Context, conn core.Conn) error {
		answer, err := languagesv1connect.NewLanguageServiceClient(conn).Export(ctx, &languagesv1.ExportRequest{Language: l.GetId()})
		if err != nil {
			return err
		}
		path := answer.GetPath()
		if here {
			path = kit.Tilde(path)
		}
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Language"), Key: "language",
			Text: w.N(answer.GetTexts(), "Wrote %d text to translate to %s.", "Wrote %d texts to translate to %s.", answer.GetTexts(), path)})
		return nil
	})
}

// languageCatalog shows every translation a language's merged catalog gives: each English text with its translation, and each plural
// form a plural has.
func languageCatalog(run kit.Run, nav kit.Nav, w *lang.Language, id, name string) {
	run.Do(w.T("Language"), func(ctx context.Context, conn core.Conn) error {
		answer, err := languagesv1connect.NewLanguageServiceClient(conn).Catalog(ctx, &languagesv1.CatalogRequest{Language: id})
		if err != nil {
			return err
		}
		var text strings.Builder
		for _, entry := range answer.GetEntries() {
			text.WriteString(entry.GetKey())
			text.WriteString("\n")
			if forms := entry.GetForms(); len(forms) > 0 {
				for _, form := range languageForms {
					if words, ok := forms[form]; ok {
						text.WriteString("  " + form + ": " + words + "\n")
					}
				}
				for _, form := range slices.Sorted(maps.Keys(forms)) {
					if !slices.Contains(languageForms, form) {
						text.WriteString("  " + form + ": " + forms[form] + "\n")
					}
				}
			} else {
				text.WriteString("  " + entry.GetText() + "\n")
			}
			text.WriteString("\n")
		}
		shown := strings.TrimSpace(text.String())
		if shown == "" {
			shown = w.T("The catalog has no translation yet.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: w.T("Translations into %s", name), Text: shown, Close: close})
		})
		return nil
	})
}
