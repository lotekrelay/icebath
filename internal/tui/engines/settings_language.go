package engines

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	languagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// catalogLimit bounds how many translations are listed at once.
const catalogLimit = 50

// setActionBtn renders a standard 3-row Settings action button that respects Disabled state.
func setActionBtn(id, label string, primary bool, tone style.Tone, disabled bool, onClick func()) *element.Element {
	mat := style.Tint
	if primary {
		mat = style.Solid
		if tone == style.ToneAuto {
			tone = style.Primary
		}
	}
	return kit.MarkTall(component.Button(component.ButtonProps{
		Props: component.Props{
			ID:         id,
			Label:      label,
			Material:   mat,
			Tone:       tone,
			Disabled:   disabled,
			FlexShrink: style.Off,
			OnClick: func(*event.MouseEvent) {
				if !disabled && onClick != nil {
					onClick()
				}
			},
		},
	}))
}

type languageData struct {
	Rev            uint64
	Busy           bool
	Err            string
	Said           string
	At             string // language the last Err or Said belongs to
	WindowOverride bool
	List           *languagesv1.ListResponse
	Catalog        *languagesv1.CatalogResponse
}

// LanguageDialogProps configures the language list opened from General settings.
type LanguageDialogProps struct {
	Runtime   *rt.Runtime
	OnClose   func()
	OnChanged func()
}

// LanguageDialog lists the installed languages, picks the one this window uses, browses translations, and exports missing ones.
var LanguageDialog = component.New(func(c *state.Ctx, p LanguageDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(languageData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	filter, setFilter := state.UseState(c, "")
	showAllCatalog, setShowAllCatalog := state.UseState(c, false)

	updateData := func(fn func(*languageData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	cli := p.Runtime.Client()
	svcs := p.Runtime.Services()
	// run executes one call for a language and shows its error on that language's row.
	run := func(id string, call func(bg context.Context) error) {
		if cli == nil || svcs == nil || svcs.Language == nil {
			return
		}
		muRef.Current.Lock()
		cur := storeRef.Current.Get()
		if cur.Busy {
			muRef.Current.Unlock()
			return
		}
		cur.Busy, cur.Err, cur.Said, cur.At = true, "", "", id
		cur.Rev++
		storeRef.Current.Set(cur)
		muRef.Current.Unlock()

		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			err := call(bg)
			updateData(func(d *languageData) {
				d.Busy = false
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				}
			})
		}()
	}
	load := func(bg context.Context) error {
		resp, err := svcs.Language.List(bg, &languagesv1.ListRequest{})
		if err == nil {
			updateData(func(d *languageData) { d.List = resp })
		}
		return err
	}

	state.UseEffect(c, func() state.Cleanup {
		run("", load)
		return nil
	}, state.On(p.Runtime))

	pick := func(own string) {
		run(own, func(bg context.Context) error {
			picked, err := cli.PickLanguage(bg, own)
			if err != nil {
				return err
			}
			updateData(func(d *languageData) {
				d.WindowOverride = own != "" || picked.By == "own"
			})
			if p.OnChanged != nil {
				p.OnChanged()
			}
			return load(bg)
		})
	}

	var body []element.Node
	if data.Err != "" && data.At == "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if cat := data.Catalog; cat != nil {
		closeCatalog := func() {
			setFilter("")
			setShowAllCatalog(false)
			updateData(func(d *languageData) { d.Catalog = nil })
		}
		needle := strings.ToLower(strings.TrimSpace(filter))
		body = append(body, component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "lang-filter", Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
					Value: state.Bind(filter, func(v string) {
						setFilter(v)
						setShowAllCatalog(false)
					}),
				},
				Placeholder: "Search translations...",
			},
			Prefix: "⌕ ",
		}))
		matches := 0
		for _, e := range cat.GetEntries() {
			key, translated := strings.NewReplacer(" ⟨plural⟩ ", " / ", "⟨", "(", "⟩", ")").Replace(e.GetKey()), e.GetText()
			if len(e.GetForms()) > 0 {
				var forms []string
				for _, name := range []string{"zero", "one", "two", "few", "many", "other"} {
					if form := e.GetForms()[name]; form != "" {
						forms = append(forms, form)
					}
				}
				translated = strings.Join(forms, " / ")
			}
			if needle != "" && !strings.Contains(strings.ToLower(key+" "+translated), needle) {
				continue
			}
			if matches++; !showAllCatalog && matches > catalogLimit {
				continue
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text(translated, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
				component.Text(key, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			))
		}
		switch {
		case matches == 0:
			body = append(body, component.Text("No matching translations", style.Style{FG: t.FGSecondary}))
		case !showAllCatalog && matches > catalogLimit:
			body = append(body, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
				component.Text(fmt.Sprintf("%d more not shown — refine filter", matches-catalogLimit), style.Style{FG: t.FGSecondary}),
				kit.SecondaryBtn("lang-catalog-more", fmt.Sprintf("Show all (%d)", matches), style.ToneAuto, func() { setShowAllCatalog(true) }),
			))
		}
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "lang-catalog-dialog",
			Title:    languageName(cat.GetLanguage()) + " translations",
			Subtitle: strings.Join(cat.GetLanguage().GetSources(), ", "),
			MaxWidth: 82,
			OnClose:  closeCatalog,
			Actions:  []element.Node{kit.SecondaryBtn("lang-catalog-back", "Back", style.ToneAuto, closeCatalog)},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
	}

	speaking := data.List.GetSpeaking()
	chosen := data.List.GetChosen()
	if data.List == nil && data.Err == "" {
		body = append(body, kit.LoadingRow(t, "Loading languages..."))
	}
	for i, each := range data.List.GetLanguages() {
		lg := each
		if i > 0 {
			body = append(body, kit.Hairline(t, 1))
		}
		var tags []string
		if lg.GetId() == speaking {
			tags = append(tags, "Current")
		}
		if lg.GetId() == chosen {
			tags = append(tags, "Profile")
		}
		desc := setFormatLanguageEndonym(lg)
		var acts []element.Node
		if lg.GetId() != speaking {
			acts = append(acts, setActionBtn("lang-use-"+lg.GetId(), "Use", false, style.ToneAuto, data.Busy, func() { pick(lg.GetId()) }))
		}
		if lg.GetId() != "en" {
			counts := fmt.Sprintf("%d of %d translated", lg.GetSaid(), lg.GetTexts())
			if desc != "" {
				desc = desc + " · " + counts
			} else {
				desc = counts
			}
			acts = append(acts,
				setActionBtn("lang-view-"+lg.GetId(), "View", false, style.ToneAuto, data.Busy, func() {
					run(lg.GetId(), func(bg context.Context) error {
						resp, err := svcs.Language.Catalog(bg, &languagesv1.CatalogRequest{Language: lg.GetId()})
						if err != nil {
							return err
						}
						// Plain words first, entries that start with a placeholder last.
						slices.SortFunc(resp.GetEntries(), func(a, b *languagesv1.Entry) int {
							if x, y := strings.HasPrefix(a.GetKey(), "%"), strings.HasPrefix(b.GetKey(), "%"); x != y {
								if x {
									return 1
								}
								return -1
							}
							return strings.Compare(a.GetKey(), b.GetKey())
						})
						setShowAllCatalog(false)
						updateData(func(d *languageData) { d.Catalog = resp })
						return nil
					})
				}),
				setActionBtn("lang-export-"+lg.GetId(), "Export", false, style.ToneAuto, data.Busy, func() {
					run(lg.GetId(), func(bg context.Context) error {
						resp, err := svcs.Language.Export(bg, &languagesv1.ExportRequest{Language: lg.GetId()})
						if err != nil {
							return err
						}
						updateData(func(d *languageData) {
							d.Said = fmt.Sprintf("Exported %s to %s", kit.Plural(int(resp.GetTexts()), "untranslated string", "untranslated strings"), resp.GetPath())
						})
						return nil
					})
				}),
			)
		}
		var notes []element.Node
		if data.At == lg.GetId() && data.Err != "" {
			notes = append(notes, component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
		} else if data.At == lg.GetId() && data.Said != "" {
			notes = append(notes, component.Text(data.Said, style.Style{FG: t.Success, TextWrap: style.WrapWord}))
		}
		body = append(body, kit.AlignedListRow(t, languageName(lg), strings.Join(tags, " · "), desc, notes, 0, acts...))
	}

	var foot element.Node
	if data.Busy && data.List != nil {
		foot = component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}})
	}
	var actions []element.Node
	overridden := data.WindowOverride || (data.List != nil && speaking != "" && ((chosen != "" && speaking != chosen) || (chosen == "" && speaking != "en")))
	if overridden {
		actions = append(actions, setActionBtn("lang-follow", "Use profile language", false, style.ToneAuto, data.Busy, func() { pick("") }))
	}
	actions = append(actions, kit.PrimaryBtn("lang-close", "Done", style.Primary, p.OnClose))
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "lang-dialog",
		Title:      "Languages",
		Subtitle:   "Selecting a language applies to this window only.",
		MaxWidth:   82,
		OnClose:    p.OnClose,
		FooterLeft: foot,
		Actions:    actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

// setFormatLanguageEndonym omits duplicate endonyms and isolates RTL scripts so LTR counts never flip.
func setFormatLanguageEndonym(lg *languagesv1.Language) string {
	end := strings.TrimSpace(lg.GetEndonym())
	eng := strings.TrimSpace(lg.GetEnglish())
	if end == "" || strings.EqualFold(end, eng) {
		return ""
	}
	if lg.GetRtl() {
		return "\u2067" + end + "\u2069"
	}
	return end
}

// languageName returns the English name of a language, or its ID when it has none.
func languageName(lg *languagesv1.Language) string {
	if name := strings.TrimSpace(lg.GetEnglish()); name != "" {
		return name
	}
	return lg.GetId()
}
