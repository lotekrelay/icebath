package views

import (
	"cmp"
	"context"
	"errors"
	"hash/maphash"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
)

// The setting keys for the profile's model shortcuts, quick commands and personalities, and for the personality new sessions use by
// default.
const (
	aliasKey       = "agent.aliases"
	quickKey       = "agent.quick_commands"
	personalityKey = "agent.prompt.personality"
	personalityOwn = "agent.prompt.personalities"
)

// aliasSettings follows the server settings listed in keys and returns a count that changes each time one of them changes, whichever
// client or file edit changed it, so a view reads its data again then.
func aliasSettings(c *m.Ctx, keys ...string) int {
	seen, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(int)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		go func() {
			n := 0
			seed := maphash.MakeSeed()
			held := make(map[string]uint64, len(keys))
			_ = client.FollowSettings(ctx, "", keys, func(changes []icebath.Change) {
				moved := false
				for _, change := range changes {
					sum := maphash.String(seed, strconv.FormatBool(change.Found)+"\x00"+change.JSON)
					if was, ok := held[change.Key]; ok && was != sum {
						moved = true
					}
					held[change.Key] = sum
				}
				if moved {
					n++
					each(n)
				}
			})
		}()
		return nil
	})
	return seen
}

// aliasView is the view for the profile's model shortcuts: short names that switch a session to a model, and optionally to a provider
// or address the shortcut sets.
func aliasView() View {
	return View{
		Target: "alias", Title: "Model shortcuts", About: "Short names for the models you switch to often", Group: GroupSession,
		Words:  "alias aliases shortcuts model switch provider endpoint",
		Render: func(open Open) m.Node { return aliasPage(open) },
	}
}

// aliasPage lists the profile's model shortcuts, makes, edits and removes them, and switches the shown session to one.
var aliasPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	changed := aliasSettings(c, aliasKey)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.AliasesResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Aliases(ctx, &agentv1.AliasesRequest{})
	}, nil, changed)
	providers := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*providerv1.ListResponse, error) {
		return providerv1connect.NewProviderServiceClient(conn).List(ctx, &providerv1.ListRequest{})
	}, nil)

	form := func(alias *agentv1.ModelAlias) {
		was := alias.GetName()
		options := []kit.Option{{Value: "", Title: w.T("The session's provider")}}
		for _, provider := range providers.Value.GetProviders() {
			if provider.GetHidden() {
				continue
			}
			options = append(options, kit.Option{Value: provider.GetName(), Title: cmp.Or(provider.GetDisplayName(), provider.GetName()),
				About: provider.GetName(), Off: provider.GetDisabled()})
		}
		title, action := w.T("New model shortcut"), w.T("Create")
		if was != "" {
			title, action = w.T("Edit %s", was), w.T("Save")
		}
		key := w.T("Leave it blank to read the key from the variable, or from the provider.")
		if alias.GetHasApiKey() {
			key = w.T("A key is kept already. Leave it blank to keep it.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: title, Action: action, Close: close,
				About: w.T("Switch to a shortcut with /model and its name, from any of the profile's sessions."),
				Fields: []kit.Field{
					{Key: "name", Label: w.T("Name"), Value: was, Hint: w.T("fast"), Needed: true,
						Help: w.T("Lowercase letters, digits, hyphens and underscores.")},
					{Key: "model", Label: w.T("Model"), Value: alias.GetModel(), Hint: "provider/model", Needed: true},
					{Key: "provider", Label: w.T("Provider"), Kind: kit.FieldChoice, Value: alias.GetProvider(), Options: options},
					{Key: "base_url", Label: w.T("Address"), Value: alias.GetBaseUrl(), Hint: "https://example.com/v1",
						Help: w.T("Leave it blank to use the provider's address.")},
					{Key: "key_env", Label: w.T("Environment variable for the key"), Value: alias.GetKeyEnv(), Hint: "MY_PROVIDER_KEY"},
					{Key: "api_key", Label: w.As("credential", "Key"), Kind: kit.FieldSecret, Help: key},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					name := strings.TrimSpace(values["name"])
					if was != "" && !strings.EqualFold(was, name) && alias.GetHasApiKey() && strings.TrimSpace(values["api_key"]) == "" {
						return errors.New(w.T("Type the key again. The kept key belongs to the old name, which goes when you rename the shortcut."))
					}
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*agentv1.SaveAliasResponse, error) {
						agent := agentv1connect.NewAgentServiceClient(conn)
						saved, err := agent.SaveAlias(ctx, &agentv1.SaveAliasRequest{Alias: &agentv1.ModelAlias{Name: name,
							Model: strings.TrimSpace(values["model"]), Provider: values["provider"], BaseUrl: strings.TrimSpace(values["base_url"]),
							KeyEnv: strings.TrimSpace(values["key_env"]), ApiKey: strings.TrimSpace(values["api_key"])}})
						if err != nil || was == "" || strings.EqualFold(was, saved.GetAlias().GetName()) {
							return saved, err
						}
						_, err = agent.RemoveAlias(ctx, &agentv1.RemoveAliasRequest{Name: was})
						return saved, err
					})
					if err == nil {
						listed.Reload()
					}
					return err
				},
			})
		})
	}
	create := func() { form(nil) }
	note := ""
	if n := len(listed.Value.GetAliases()); n > 0 {
		note = w.N(n, "%d shortcut", "%d shortcuts", n)
	}
	return kit.Browse(kit.BrowseProps[*agentv1.ModelAlias]{
		Page: kit.PageProps{
			Title: w.T("Model shortcuts"), Close: open.Close, Busy: run.Busy || listed.Loading && listed.Ready, Note: note,
			Actions: []kit.Action{
				{Key: "n", Title: w.T("new"), Run: create},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(aliasKey) }},
			},
		},
		ID: "aliases", Items: listed.Value.GetAliases(), Choose: strings.ToLower(strings.TrimSpace(open.Argument)),
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No model shortcuts"),
			About:  w.T("A shortcut is a short name for a model, so /model and the name switches to it."),
			Action: &kit.Action{Title: w.T("New shortcut"), Run: create}},
		Row: func(alias *agentv1.ModelAlias) kit.Row {
			row := kit.Row{Key: alias.GetName(), Title: alias.GetName(), Note: alias.GetModel(), Plain: true}
			if provider := alias.GetProvider(); provider != "" {
				row.Note = w.As("model and provider", "%s on %s", alias.GetModel(), provider)
			}
			switch {
			case alias.GetBaseUrl() != "":
				row.Badge = w.T("own address")
			case alias.GetHasApiKey() || alias.GetKeyEnv() != "":
				row.Badge = w.T("own key")
			}
			return row
		},
		Detail: func(alias *agentv1.ModelAlias) m.Node {
			kept := ""
			if alias.GetHasApiKey() {
				kept = w.T("Kept with the profile's keys")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, alias.GetName(), ""),
				kit.Facts([]kit.Fact{
					{Name: w.T("Model"), Value: alias.GetModel(), Code: true},
					{Name: w.T("Provider"), Value: cmp.Or(alias.GetProvider(), w.T("The session's provider"))},
					{Name: w.T("Address"), Value: alias.GetBaseUrl(), Code: true},
					{Name: w.T("Key from"), Value: alias.GetKeyEnv(), Code: true},
					{Name: w.As("credential", "Key"), Value: kept},
				}),
				kit.Part(th, w.T("Switch to it"), kit.Block(th, "/model "+alias.GetName())),
			)
		},
		Actions: func(alias *agentv1.ModelAlias) []kit.Action {
			name := alias.GetName()
			return []kit.Action{
				{Key: "enter", Title: w.T("use"), Main: true, Run: func() {
					run.Do(w.T("Model"), func(ctx context.Context, _ core.Conn) error {
						said, err := app.SetModel(ctx, "", name, "")
						if err == nil && said != "" {
							app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Model"), Text: said, Key: "model"})
						}
						return err
					})
				}},
				{Key: "e", Title: w.T("edit"), Run: func() { form(alias) }},
				{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the shortcut %s?", name), Danger: true, Action: w.T("Remove"),
							Close: close, About: w.T("/model %s no longer switches to the model. Sessions that use the model keep it.", name),
							Run: func(ctx context.Context) error {
								_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*agentv1.RemoveAliasResponse, error) {
									return agentv1connect.NewAgentServiceClient(conn).RemoveAlias(ctx, &agentv1.RemoveAliasRequest{Name: name})
								})
								if err == nil {
									listed.Reload()
								}
								return err
							}})
					})
				}},
				{Key: "c", Title: w.T("copy command"), Run: func() { clip.Copy("/model " + name) }},
			}
		},
	})
})

// quickView is the view for the profile's quick commands: the user's own slash commands that run a shell command or another slash
// command.
func quickView() View {
	return View{
		Target: "quick", Title: "Quick commands", About: "Your own slash commands that run a shell command or another command",
		Group: GroupSession, Words: "quick commands custom slash shell alias macro",
		Render: func(open Open) m.Node { return quickPage(open) },
	}
}

// quickPage lists the profile's quick commands, makes, edits and removes them, and runs a quick command in the shown session.
var quickPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	changed := aliasSettings(c, quickKey)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.QuickCommandsResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).QuickCommands(ctx, &agentv1.QuickCommandsRequest{})
	}, nil, changed)

	kinds := []kit.Option{
		{Value: "exec", Title: w.T("Run a shell command"), About: w.T("It runs in the session's folder and shows what the command printed.")},
		{Value: "alias", Title: w.T("Run another slash command"), About: w.T("It runs that command with any words you add.")},
	}
	kind := func(command *agentv1.QuickCommand) string {
		if command.GetType() == "alias" {
			return w.T("Runs another slash command")
		}
		return w.T("Runs a shell command")
	}
	form := func(command *agentv1.QuickCommand) {
		was := command.GetName()
		title, action := w.T("New quick command"), w.T("Create")
		if was != "" {
			title, action = w.T("Edit /%s", was), w.T("Save")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: title, Action: action, Close: close,
				About: w.T("A quick command is your own slash command, offered in all the profile's sessions."),
				Fields: []kit.Field{
					{Key: "name", Label: w.T("Name"), Value: was, Hint: w.T("deploy"), Needed: true,
						Help: w.T("Typed after a slash. Lowercase letters, digits, hyphens and underscores.")},
					{Key: "type", Label: w.T("Kind"), Kind: kit.FieldChoice, Value: cmp.Or(command.GetType(), "exec"), Options: kinds},
					{Key: "command", Label: w.T("Command"), Value: command.GetCommand(), Hint: w.T("make deploy"), Needed: true,
						Help: w.T("A shell command, or a slash command such as /model fast.")},
					{Key: "description", Label: w.T("Purpose"), Value: command.GetDescription(), Hint: w.T("Deploy the site")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					name := strings.TrimPrefix(strings.TrimSpace(values["name"]), "/")
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*agentv1.SaveQuickCommandResponse, error) {
						agent := agentv1connect.NewAgentServiceClient(conn)
						saved, err := agent.SaveQuickCommand(ctx, &agentv1.SaveQuickCommandRequest{Command: &agentv1.QuickCommand{Name: name,
							Type: values["type"], Command: strings.TrimSpace(values["command"]), Description: strings.TrimSpace(values["description"])}})
						if err != nil || was == "" || strings.EqualFold(was, saved.GetCommand().GetName()) {
							return saved, err
						}
						_, err = agent.RemoveQuickCommand(ctx, &agentv1.RemoveQuickCommandRequest{Name: was})
						return saved, err
					})
					if err == nil {
						listed.Reload()
					}
					return err
				},
			})
		})
	}
	create := func() { form(nil) }
	note := ""
	if n := len(listed.Value.GetCommands()); n > 0 {
		note = w.N(n, "%d command", "%d commands", n)
	}
	return kit.Browse(kit.BrowseProps[*agentv1.QuickCommand]{
		Page: kit.PageProps{
			Title: w.T("Quick commands"), Close: open.Close, Busy: listed.Loading && listed.Ready, Note: note,
			Actions: []kit.Action{
				{Key: "n", Title: w.T("new"), Run: create},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(quickKey) }},
			},
		},
		ID: "quick", Items: listed.Value.GetCommands(), Choose: strings.TrimPrefix(strings.ToLower(strings.TrimSpace(open.Argument)), "/"),
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No quick commands"),
			About:  w.T("A quick command is your own slash command that runs a shell command or another slash command."),
			Action: &kit.Action{Title: w.T("New quick command"), Run: create}},
		Row: func(command *agentv1.QuickCommand) kit.Row {
			badge := w.T("shell")
			if command.GetType() == "alias" {
				badge = w.T("command")
			}
			return kit.Row{Key: command.GetName(), Title: "/" + command.GetName(), Plain: true, Badge: badge,
				Note: kit.OneLine(cmp.Or(command.GetDescription(), command.GetCommand())), Find: command.GetCommand()}
		},
		Detail: func(command *agentv1.QuickCommand) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, "/"+command.GetName(), command.GetDescription()),
				kit.Facts([]kit.Fact{{Name: w.T("Kind"), Value: kind(command)}}),
				kit.Part(th, w.T("Command"), kit.Block(th, command.GetCommand())),
			)
		},
		Actions: func(command *agentv1.QuickCommand) []kit.Action {
			name, text := command.GetName(), command.GetCommand()
			return []kit.Action{
				{Key: "enter", Title: w.T("run"), Main: true, Run: func() {
					app.Send(core.Outgoing{Text: "/" + name}, func(err error) {
						if err != nil {
							app.Fail("/"+name, err)
						}
					})
					nav.Home()
				}},
				{Key: "a", Title: w.T("add words"), Run: func() { nav.Compose("/" + name + " ") }},
				{Key: "e", Title: w.T("edit"), Run: func() { form(command) }},
				{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove /%s?", name), Danger: true, Action: w.T("Remove"), Close: close,
							About: w.T("The command is no longer offered in the profile's sessions."),
							Run: func(ctx context.Context) error {
								_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*agentv1.RemoveQuickCommandResponse, error) {
									return agentv1connect.NewAgentServiceClient(conn).RemoveQuickCommand(ctx, &agentv1.RemoveQuickCommandRequest{Name: name})
								})
								if err == nil {
									listed.Reload()
								}
								return err
							}})
					})
				}},
				{Key: "c", Title: w.T("copy command"), Run: func() { clip.Copy(text) }},
			}
		},
	})
})

// personalityView is the view for the agent's personalities: those icebath brings and those the profile adds.
func personalityView() View {
	return View{
		Target: "personality", Title: "Personalities", About: "How the agent sounds, and your own personalities", Group: GroupSession,
		Words:  "personality persona tone style voice character",
		Render: func(open Open) m.Node { return personalityPage(open) },
	}
}

// personalityItem is one personality the view lists: no personality, one icebath brings, or one the profile adds.
type personalityItem struct {
	// name is what /personality takes, title and about what the server calls it and says about it
	name, title, about string
	// own is the profile's own personality with this name, nil when icebath brings it
	own *agentv1.Personality
	// current says the profile's new sessions start with it, and off says it cannot be chosen now
	current, off bool
}

// personalityPage lists every personality and marks the default for new sessions. It uses a personality in the shown session, and
// makes, edits and removes the profile's own personalities.
var personalityPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	id := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	changed := aliasSettings(c, personalityKey, personalityOwn)
	setting := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.GetResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: personalityKey})
	}, nil, changed)
	own := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.PersonalitiesResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Personalities(ctx, &agentv1.PersonalitiesRequest{})
	}, nil, changed)

	written := strings.ToLower(strings.Trim(strings.TrimSpace(setting.Value.GetSetting().GetValue()), `"'`))
	byName := map[string]*agentv1.Personality{}
	for _, personality := range own.Value.GetPersonalities() {
		byName[personality.GetName()] = personality
	}
	items := []personalityItem{{name: "none", title: w.T("None"), about: w.T("The agent's own tone"), current: setting.Ready && written == ""}}
	listed := map[string]bool{}
	for _, option := range setting.Value.GetSetting().GetOptions() {
		name := option.GetValue()
		if name == "" {
			continue
		}
		listed[name] = true
		items = append(items, personalityItem{name: name, title: cmp.Or(option.GetTitle(), name), about: option.GetDescription(),
			own: byName[name], current: option.GetCurrent() || strings.EqualFold(name, written), off: option.GetUnavailable()})
	}
	for _, personality := range own.Value.GetPersonalities() {
		if !listed[personality.GetName()] {
			items = append(items, personalityItem{name: personality.GetName(), title: personality.GetName(),
				about: personality.GetDescription(), own: personality, current: strings.EqualFold(personality.GetName(), written)})
		}
	}
	reload := func() {
		setting.Reload()
		own.Reload()
	}
	form := func(item personalityItem) {
		was := item.own.GetName()
		title, action := w.T("New personality"), w.T("Create")
		switch {
		case was != "":
			title, action = w.T("Edit %s", item.title), w.T("Save")
		case item.name != "":
			title, action = w.T("Make %s your own", item.title), w.T("Save")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: title, Action: action, Close: close,
				About: w.T("A personality is instructions the agent follows for how it speaks. It needs instructions, a tone or a style."),
				Fields: []kit.Field{
					{Key: "name", Label: w.T("Name"), Value: cmp.Or(was, item.name), Hint: w.T("calm"), Needed: true,
						Help: w.T("Lowercase letters, digits, hyphens and underscores. A name icebath brings is replaced by yours.")},
					{Key: "description", Label: w.T("Description"), Value: cmp.Or(item.own.GetDescription(), item.about),
						Hint: w.T("Patient and brief")},
					{Key: "system_prompt", Label: w.T("Instructions"), Kind: kit.FieldLong, Value: item.own.GetSystemPrompt(),
						Hint: w.T("Answer calmly, in short sentences.")},
					{Key: "tone", Label: w.T("Tone"), Value: item.own.GetTone(), Hint: w.T("warm")},
					{Key: "style", Label: w.T("Style"), Value: item.own.GetStyle(), Hint: w.T("plain words, no jargon")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					name := strings.TrimSpace(values["name"])
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*agentv1.SavePersonalityResponse, error) {
						agent := agentv1connect.NewAgentServiceClient(conn)
						saved, err := agent.SavePersonality(ctx, &agentv1.SavePersonalityRequest{Personality: &agentv1.Personality{Name: name,
							Description: strings.TrimSpace(values["description"]), SystemPrompt: strings.TrimSpace(values["system_prompt"]),
							Tone: strings.TrimSpace(values["tone"]), Style: strings.TrimSpace(values["style"])}})
						if err != nil || was == "" || strings.EqualFold(was, saved.GetPersonality().GetName()) {
							return saved, err
						}
						_, err = agent.RemovePersonality(ctx, &agentv1.RemovePersonalityRequest{Name: was})
						return saved, err
					})
					if err == nil {
						reload()
					}
					return err
				},
			})
		})
	}
	create := func() { form(personalityItem{}) }
	choose := strings.ToLower(strings.TrimSpace(open.Argument))
	if choose == "" {
		for _, item := range items {
			if item.current {
				choose = item.name
			}
		}
	}
	note := ""
	for _, item := range items {
		if item.current {
			note = w.T("New sessions start with %s", item.title)
		}
	}
	page := kit.PageProps{
		Title: w.T("Personalities"), Close: open.Close, Busy: run.Busy || setting.Loading && setting.Ready, Note: note,
		Actions: []kit.Action{
			{Key: "n", Title: w.T("new"), Run: create},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(personalityKey) }},
		},
	}
	if waiting := !setting.Ready && setting.Problem == "" || !own.Ready && own.Problem == ""; waiting || !setting.Ready && !own.Ready {
		problem := ""
		if !waiting {
			problem = cmp.Or(setting.Problem, own.Problem)
		}
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: waiting, Problem: problem}))
	}
	return kit.Browse(kit.BrowseProps[personalityItem]{
		Page: page, ID: "personalities", Items: items, Choose: choose,
		Row: func(item personalityItem) kit.Row {
			// Every row goes without a mark, so the titles line up, and the badge says which one new sessions start with.
			row := kit.Row{Key: item.name, Title: item.title, Note: kit.OneLine(item.about), Plain: true, Dim: item.off}
			switch {
			case item.current:
				row.Badge = w.T("new sessions")
			case item.own != nil:
				row.Badge = w.T("yours")
			}
			return row
		},
		Detail: func(item personalityItem) m.Node {
			source, named := w.T("Built into icebath"), item.name
			switch {
			case item.name == "none":
				source, named = "", ""
			case item.own != nil:
				source = w.T("Yours, in the profile's settings")
			}
			var instructions m.Node
			if text := item.own.GetSystemPrompt(); text != "" {
				instructions = kit.Block(th, text)
			}
			var locked, problem m.Node
			if why := setting.Value.GetSetting().GetLocked(); why != "" {
				locked = kit.Items(th, core.ToneWarn, why)
			}
			if said := cmp.Or(setting.Problem, own.Problem); said != "" {
				problem = m.Text(said, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, item.title, item.about),
				kit.Facts([]kit.Fact{
					{Name: w.T("Name"), Value: named, Code: true},
					{Name: w.T("From"), Value: source},
					{Name: w.T("Tone"), Value: item.own.GetTone()},
					{Name: w.T("Style"), Value: item.own.GetStyle()},
				}),
				kit.Part(th, w.T("Instructions"), instructions),
				kit.Part(th, w.T("Choosing one for new sessions"), locked),
				problem,
			)
		},
		Actions: func(item personalityItem) []kit.Action {
			name, text := item.name, item.own.GetSystemPrompt()
			locked := setting.Value.GetSetting().GetLocked()
			setDefault := func() {
				run.Do(w.T("Personality"), func(ctx context.Context, conn core.Conn) error {
					var value any
					if name != "none" {
						value = name
					}
					encoded, err := icebath.EncodeValue(value)
					if err != nil {
						return err
					}
					answer, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: personalityKey, Value: encoded})
					if err != nil {
						return err
					}
					if note := strings.TrimSpace(answer.GetNote()); note != "" {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Personality"), Text: note, Key: "personality"})
					}
					reload()
					return nil
				})
			}
			defaultOff := cmp.Or(locked, off(item.current, w.T("New sessions already start with this personality.")),
				off(item.off, w.T("This personality cannot be chosen now.")))
			var acts []kit.Action
			if id == "" {
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("default for new sessions"), Main: true, Off: defaultOff, Run: setDefault})
			} else {
				acts = append(acts,
					kit.Action{Key: "enter", Title: w.T("use"), Main: true,
						Off: off(item.off, w.T("This personality cannot be chosen now.")),
						Run: func() {
							run.Do(w.T("Personality"), func(ctx context.Context, _ core.Conn) error {
								answer, err := app.Run(ctx, "/personality "+name)
								if err != nil {
									return err
								}
								tone := core.ToneGood
								if answer.GetOutcome() != "ran" {
									tone = core.ToneError
								}
								if said := strings.TrimSpace(answer.GetOutput()); said != "" {
									app.Notify(core.Note{Tone: tone, Title: w.T("Personality"), Text: said, Key: "personality"})
								}
								reload()
								return nil
							})
						}},
					kit.Action{Title: w.T("default for new sessions"), Off: defaultOff, Run: setDefault},
				)
			}
			if name == "none" {
				return acts
			}
			acts = append(acts, kit.Action{Key: "e", Title: w.T("edit"), Run: func() { form(item) }})
			if item.own != nil {
				acts = append(acts, kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the personality %s?", item.title), Danger: true, Action: w.T("Remove"),
							Close: close,
							About: w.T("Its instructions are deleted. When new sessions start with it, they start with no personality instead."),
							Run: func(ctx context.Context) error {
								_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*agentv1.RemovePersonalityResponse, error) {
									return agentv1connect.NewAgentServiceClient(conn).RemovePersonality(ctx, &agentv1.RemovePersonalityRequest{Name: name})
								})
								if err == nil {
									reload()
								}
								return err
							}})
					})
				}})
			}
			if text != "" {
				acts = append(acts, kit.Action{Key: "c", Title: w.T("copy instructions"), Run: func() { clip.Copy(text) }})
			}
			return acts
		},
	})
})
