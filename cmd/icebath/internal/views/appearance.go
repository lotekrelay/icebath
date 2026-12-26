package views

import (
	"cmp"
	"context"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// appearanceView holds how this window looks: the settings the client keeps on this computer, which no server sees.
func appearanceView() View {
	return View{
		Target: "appearance", Also: []string{"theme", "skin"}, Title: "Appearance", About: "This window's colors, spacing and motion",
		Group: GroupSystem, Words: "theme dark light color accent compact animation look",
		Render: func(open Open) m.Node { return appearancePage(open) },
	}
}

// appearanceChoice is one way to set a setting for the window's look.
type appearanceChoice struct {
	// value is what the setting is set to, title what the user reads, and about what it does
	value, title, about string
}

// appearanceSetting is one setting for the window's look.
type appearanceSetting struct {
	// key tells the setting from the others, title is its name and about explains it
	key, title, about string
	// choices are the values it takes, value reads the one in use and set writes one
	choices []appearanceChoice
	value   func(core.Prefs) string
	set     func(*core.Prefs, string)
}

// appearanceSettings returns the settings for the window's look, in the window's language.
func appearanceSettings(w *lang.Language) []appearanceSetting {
	accents := make([]appearanceChoice, 0, len(kit.Accents))
	for _, accent := range kit.Accents {
		accents = append(accents, appearanceChoice{value: accent.Name, title: w.Copy("", accent.Title)})
	}
	onOff := func(on, off string) []appearanceChoice {
		return []appearanceChoice{{value: "on", title: on}, {value: "off", title: off}}
	}
	flag := func(on bool) string {
		if on {
			return "on"
		}
		return "off"
	}
	return []appearanceSetting{
		{key: "mode", title: w.T("Colors"), about: w.T("Whether the window is dark or light."),
			choices: []appearanceChoice{
				{value: "auto", title: w.T("Follow the terminal"), about: w.T("Dark in a dark terminal and light in a light one")},
				{value: "dark", title: w.T("Dark")},
				{value: "light", title: w.T("Light")},
			},
			value: func(p core.Prefs) string { return cmp.Or(p.Mode, "auto") },
			set:   func(p *core.Prefs, v string) { p.Mode = v }},
		{key: "accent", title: w.T("Accent"), about: w.T("The color that marks the chosen item and the main action."),
			choices: accents,
			value:   func(p core.Prefs) string { return cmp.Or(p.Accent, kit.Accents[0].Name) },
			set:     func(p *core.Prefs, v string) { p.Accent = v }},
		{key: "compact", title: w.T("Spacing"), about: w.T("How much room buttons and cards take."),
			choices: onOff(w.T("Compact"), w.T("Comfortable")),
			value:   func(p core.Prefs) string { return flag(p.Compact) },
			set:     func(p *core.Prefs, v string) { p.Compact = v == "on" }},
		{key: "still", title: w.T("Motion"), about: w.T("Whether things move when they change."),
			choices: onOff(w.T("Still"), w.T("Animated")),
			value:   func(p core.Prefs) string { return flag(p.Still) },
			set:     func(p *core.Prefs, v string) { p.Still = v == "on" }},
		{key: "reasoning", title: w.T("Reasoning"), about: w.T("Whether the model's reasoning shows in full or as one line you can unfold."),
			choices: onOff(w.T("In full"), w.T("One line")),
			value:   func(p core.Prefs) string { return flag(p.Reasoning) },
			set:     func(p *core.Prefs, v string) { p.Reasoning = v == "on" }},
		{key: "sidebar", title: w.T("Session list"), about: w.T("When the sessions show beside the conversation."),
			choices: []appearanceChoice{
				{value: "", title: w.T("When the window is wide")},
				{value: "on", title: w.T("Always")},
				{value: "off", title: w.T("Never")},
			},
			value: func(p core.Prefs) string { return p.Sidebar },
			set:   func(p *core.Prefs, v string) { p.Sidebar = v }},
		{key: "details", title: w.T("Session details"), about: w.T("Whether the tasks, agents and numbers of the session show beside the conversation."),
			choices: onOff(w.T("Shown"), w.T("Hidden")),
			value:   func(p core.Prefs) string { return flag(p.Details) },
			set:     func(p *core.Prefs, v string) { p.Details = v == "on" }},
		{key: "archived", title: w.T("Archived sessions"), about: w.T("Whether the session list includes archived sessions too."),
			choices: onOff(w.T("Listed"), w.T("Hidden")),
			value:   func(p core.Prefs) string { return flag(p.Archived) },
			set:     func(p *core.Prefs, v string) { p.Archived = v == "on" }},
	}
}

// appearancePage lists the settings for the window's look with the value of each, and changes one with Enter.
var appearancePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	prefs := m.UseStore(c, app.Prefs)
	settings := appearanceSettings(w)
	named := func(setting appearanceSetting) appearanceChoice {
		value := setting.value(prefs)
		for _, choice := range setting.choices {
			if choice.value == value {
				return choice
			}
		}
		return setting.choices[0]
	}
	change := func(setting appearanceSetting, value string) {
		app.SetPrefs(func(p *core.Prefs) { setting.set(p, value) })
		if setting.key == "archived" {
			app.ShowArchived(value == "on")
		}
	}
	return kit.Browse(kit.BrowseProps[appearanceSetting]{
		Page: kit.PageProps{Title: w.T("Appearance"), Close: open.Close, Note: w.T("kept on this computer"),
			Actions: []kit.Action{{Key: "l", Title: w.T("language"), Run: func() { nav.Open("language", "") }}}},
		ID:     "appearance",
		Items:  settings,
		Choose: open.Argument,
		Row: func(setting appearanceSetting) kit.Row {
			return kit.Row{Key: setting.key, Title: setting.title, Note: named(setting).title, Plain: true}
		},
		Detail: func(setting appearanceSetting) m.Node {
			current := setting.value(prefs)
			lines := make([]m.Node, 0, len(setting.choices))
			for _, choice := range setting.choices {
				mark, ink := "○", th.FGSecondary
				if choice.value == current {
					mark, ink = "●", th.Primary
				}
				lines = append(lines, m.Row(m.Props{Key: "choice:" + choice.value, Style: m.NewStyle().WPct(100).GapAll(1).CursorShape(m.MouseShapePointer),
					OnClick: func(*m.MouseEvent) { change(setting, choice.value) }},
					m.Text(mark, m.NewStyle().FGColor(ink).W(1).Fixed()),
					m.Text(choice.title, kit.Line().FGColor(th.FG)),
					m.Text(choice.about, kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
				))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, setting.title, setting.about),
				m.Col(m.Props{Style: m.NewStyle().WPct(100)}, lines...),
			)
		},
		Actions: func(setting appearanceSetting) []kit.Action {
			return []kit.Action{{Key: "enter", Title: w.T("change"), Main: true, Run: func() {
				if len(setting.choices) <= 3 {
					// A setting with few values steps to the next one, which is quicker than a list to pick from.
					current := setting.value(prefs)
					for n, choice := range setting.choices {
						if choice.value == current {
							change(setting, setting.choices[(n+1)%len(setting.choices)].value)
							return
						}
					}
					change(setting, setting.choices[0].value)
					return
				}
				options := make([]kit.Option, 0, len(setting.choices))
				for _, choice := range setting.choices {
					options = append(options, kit.Option{Value: choice.value, Title: choice.title, About: choice.about})
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Pick(kit.PickProps{Title: setting.title, Options: options, Current: setting.value(prefs), Close: close,
						Submit: func(_ context.Context, value string) error {
							change(setting, value)
							return nil
						}})
				})
			}}}
		},
	})
})
