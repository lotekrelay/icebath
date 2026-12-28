// Package model has the views for the agent's replies: the open session's model and its settings, the reasoning effort, the profile's
// personalities and quick commands, and the size of a new session's prompt. While the chat does not have a session, the views change the
// profile's defaults for new sessions.
package model

import (
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	group := kit.T("Models")
	return []kit.View{{
		ID: "model", Title: kit.T("Model"), Group: group,
		About:    kit.T("Which model answers, how fast, on which account, and what happens when it fails"),
		Aliases:  []string{"fast", "busy", "moa", "fallbacks"},
		Keywords: []string{"switch", "speed", "queue", "steer", "interrupt", "mixture", "account", "fallback", "shortcut", "alias", "edits"},
		Render:   func(arg string) element.Node { return modelView(newBoard(aimAt(arg))) },
	}, {
		ID: "reasoning", Title: kit.T("Reasoning effort"), Group: group,
		About:    kit.T("How much the model thinks before it answers"),
		Keywords: []string{"effort", "thinking"},
		Render:   func(arg string) element.Node { return reasoningView(firstWord(arg)) },
	}, {
		ID: "personality", Title: kit.T("Personalities"), Group: group,
		About:    kit.T("How the agent talks, and your own slash commands"),
		Aliases:  []string{"quick-commands"},
		Keywords: []string{"persona", "tone", "style", "quick command", "exec"},
		Render: func(arg string) element.Node {
			return personalityView(strings.ToLower(strings.TrimSpace(arg)))
		},
	}, {
		ID: "size", Title: kit.T("Prompt size"), Group: group,
		About:    kit.T("The size of a new session's prompt, part by part"),
		Keywords: []string{"tokens", "system prompt", "tools", "context files", "surface"},
		Render:   func(arg string) element.Node { return sizeView(newMeasure(arg)) },
	}}
}

// Tabs in the model view.
const (
	tabModels    = "models"
	tabReplies   = "replies"
	tabMixtures  = "mixtures"
	tabAccount   = "account"
	tabFallbacks = "fallbacks"
	tabShortcuts = "shortcuts"
)

// aim is the model view's parsed argument.
type aim struct {
	tab      string // Initial tab
	words    string // Search words for the models
	provider string // Provider filter. Empty shows all providers.
	start    string // Option to select first, such as a speed
	live     bool   // Whether to check the fallback models with requests
	fresh    bool   // Whether to fetch new model lists
}

// aimAt parses the argument to /model. The argument can also start with the name of another command that opens this view, followed by that
// command's own argument.
func aimAt(arg string) aim {
	words := strings.Fields(arg)
	head := strings.ToLower(firstWord(arg))
	rest := ""
	if len(words) > 1 {
		rest = strings.Join(words[1:], " ")
	}
	switch head {
	case "fast":
		return aim{tab: tabReplies, start: "speed:" + speedOf(firstWord(rest))}
	case "busy":
		return aim{tab: tabReplies, start: "busy:" + strings.ToLower(firstWord(rest))}
	case "moa":
		return aim{tab: tabMixtures, start: strings.TrimSpace(strings.TrimPrefix(rest, "use "))}
	case "fallbacks", "--live", "live":
		return aim{tab: tabFallbacks, live: strings.Contains(arg, "live")}
	case tabMixtures, tabAccount, tabShortcuts, tabReplies:
		return aim{tab: head}
	}
	at := aim{tab: tabModels}
	var named []string
	for i := 0; i < len(words); i++ {
		flag, value, joined := strings.Cut(words[i], "=")
		take := func() string {
			if !joined && i+1 < len(words) {
				i++
				value = words[i]
			}
			return value
		}
		switch flag {
		case "--provider":
			at.provider = take()
		case "--account":
			at.tab, at.start = tabAccount, take()
		case "--reasoning":
			take()
		case "--refresh":
			at.fresh = true
		case "--global", "--session", "--once", "reset":
		default:
			named = append(named, words[i])
		}
	}
	at.words = strings.Join(named, " ")
	return at
}

// speedOf returns the speed for an argument to /fast.
func speedOf(word string) string {
	switch word = strings.ToLower(word); word {
	case "on":
		return "fast"
	case "off":
		return "normal"
	case "ultra":
		return "ultrafast"
	}
	return word
}

// firstWord returns the first word in text.
func firstWord(text string) string {
	if words := strings.Fields(text); len(words) > 0 {
		return words[0]
	}
	return ""
}

// board is the model view's state while it is open.
type board struct {
	aim      aim
	tab      *state.Store[string] // Open tab
	words    *state.Store[string] // Search words for the models
	provider *state.Store[string] // Provider filter. Empty shows all providers.
	fetched  *state.Store[int]    // How often the user has asked for new model lists
	account  *state.Store[string] // Provider to show accounts for. Empty means the session's provider.
	live     *state.Store[liveCheck]
	landed   *landing
}

func newBoard(at aim) *board {
	fetched := 0
	if at.fresh {
		fetched = 1
	}
	return &board{
		aim: at, tab: state.NewStore(at.tab), words: state.NewStore(at.words), provider: state.NewStore(at.provider),
		fetched: state.NewStore(fetched), account: state.NewStore(""), live: state.NewStore(liveCheck{}), landed: &landing{},
	}
}

// modelView shows the session's model at the top and its settings in tabs below.
var modelView = component.New(func(c *state.Ctx, b *board) element.Node {
	s := useSight(c, modelKeys...)
	list := useCatalog(c, state.Use(c, b.fetched))
	panels := []component.Panel{
		{Item: component.Item{ID: tabModels, Label: kit.T("Models")}, Content: modelsTab(modelsProps{sight: s, board: b, list: list})},
		{Item: component.Item{ID: tabReplies, Label: kit.T("Replies")}, Content: repliesTab(partProps{sight: s, board: b})},
		{Item: component.Item{ID: tabMixtures, Label: kit.T("Mixtures")}, Content: mixturesTab(partProps{sight: s, board: b})},
		{Item: component.Item{ID: tabAccount, Label: kit.T("Account")}, Content: accountTab(partProps{sight: s, board: b})},
		{Item: component.Item{ID: tabFallbacks, Label: kit.T("Fallbacks")}, Content: fallbacksTab(partProps{sight: s, board: b})},
		{Item: component.Item{ID: tabShortcuts, Label: kit.T("Shortcuts")}, Content: shortcutsTab(modelsProps{sight: s, board: b, list: list})},
	}
	return kit.Body(kit.BodyProps{},
		standing(s),
		element.Provide(landings, b.landed, component.Tabs(component.TabsProps{
			Props: component.Props{Style: kit.Fill}, Panels: panels, Selected: state.Use(c, b.tab.Binding()),
		})),
	)
})

// partProps are the props for a tab in the model view.
type partProps struct {
	sight
	board *board
}

// standing shows the session's model and settings, or the defaults for a new session. It also shows why the next message cannot be
// answered, if there is a problem.
func standing(s sight) element.Node {
	r := s.chat.Value
	if r == nil {
		if s.chat.Err != nil {
			return kit.Failed(s.chat.Err, s.chat.Reload)
		}
		return kit.Loading("")
	}
	model := kit.Or(r.GetModel(), kit.T("No model"))
	if r.GetModel() == "" && r.GetProvider() != "" {
		model = kit.T("The provider's default model")
	}
	where := kit.T("New sessions start with this. The chat has no session yet.")
	switch {
	case s.own() && r.GetOwnModel():
		where = kit.T("chosen for this session")
	case s.own():
		where = kit.T("the default for new sessions")
	}
	speed := s.set.title(keySpeed, r.GetSpeed())
	if r.GetSpeed() != "" && r.GetSpeed() != "normal" && r.GetTier() == "" {
		speed = kit.T("%s, currently at normal speed", speed)
	}
	parts := joined(
		labelled(kit.T("Effort"), kit.Or(effortTitle(s.set, r.GetEffort()), kit.T("the model's default"))),
		labelled(kit.T("Speed"), speed),
		labelled(kit.T("While busy"), s.set.title(keyBusy, r.GetBusy())),
		labelled(kit.T("Mixture"), r.GetMixture()),
		labelled(kit.T("Account"), r.GetAccountTitle()),
	)
	var once, unready element.Node
	if next := r.GetModelOnce(); next != "" {
		once = kit.Banner(style.Primary, kit.T("The next reply comes from %s. After that, the session returns to its own model.", next))
	}
	if !r.GetReady() {
		unready = kit.Banner(style.Warning, kit.Or(r.GetUnready(), kit.T("Messages cannot be answered right now.")))
	}
	return component.Col(component.Props{FlexShrink: style.Off},
		component.Row(component.Props{Gap: 2}, kit.Strong(model), kit.Quiet(joined(r.GetProviderTitle(), where))),
		kit.Quiet(parts), once, unready)
}

// labelled returns a name and a value as one text, or an empty string without a value.
func labelled(name, value string) string {
	if value == "" {
		return ""
	}
	return name + ": " + value
}
