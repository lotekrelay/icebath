package engines

import (
	"context"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// Tabs of LibraryDialog.
const (
	LibraryAliases       = "aliases"
	LibraryCommands      = "commands"
	LibraryPersonalities = "personalities"
)

type libraryForm struct {
	Edit        bool
	HasKey      bool
	ClearKey    bool
	Model       string
	Provider    string
	BaseURL     string
	APIKey      string
	KeyEnv      string
	Kind        string
	Name        string
	Command     string
	Description string
	Prompt      string
	Tone        string
	Style       string
}

type libraryState struct {
	Rev           uint64
	Profile       string
	Loaded        bool
	Busy          bool
	Err           string
	PendingNotice string
	Aliases       []*agentv1.ModelAlias
	Commands      []*agentv1.QuickCommand
	Personalities []*agentv1.Personality
	Providers     []*providerv1.Provider
	Form          *libraryForm
	Remove        string
}

// LibraryDialogProps configures the model alias, quick command and personality dialog.
type LibraryDialogProps struct {
	Runtime  *rt.Runtime
	Tab      string
	OnClose  func()
	OnNotice func(string)
}

// LibraryDialog lists, adds, edits and removes the active profile's model aliases, quick commands and personalities.
var LibraryDialog = component.New(func(c *state.Ctx, p LibraryDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(libraryState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	tab, setTab := state.UseState(c, p.Tab)

	profile := shell.Profile
	svcs := p.Runtime.Services()

	update := func(fn func(*libraryState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	setForm := func(fn func(*libraryForm)) {
		update(func(s *libraryState) {
			if s.Form == nil {
				return
			}
			next := *s.Form
			fn(&next)
			s.Form = &next
			s.Err = ""
		})
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}

	reload := func() {
		if svcs == nil || svcs.Agent == nil {
			update(func(s *libraryState) { s.Loaded, s.Err = true, "Disconnected from server" })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var aliases *agentv1.AliasesResponse
			var commands *agentv1.QuickCommandsResponse
			var personalities *agentv1.PersonalitiesResponse
			var providers *providerv1.ListResponse
			var errs [4]error
			wg.Add(4)
			go func() {
				defer wg.Done()
				aliases, errs[0] = svcs.Agent.Aliases(bg, &agentv1.AliasesRequest{Profile: profile})
			}()
			go func() {
				defer wg.Done()
				commands, errs[1] = svcs.Agent.QuickCommands(bg, &agentv1.QuickCommandsRequest{Profile: profile})
			}()
			go func() {
				defer wg.Done()
				personalities, errs[2] = svcs.Agent.Personalities(bg, &agentv1.PersonalitiesRequest{Profile: profile})
			}()
			go func() {
				defer wg.Done()
				providers, errs[3] = svcs.Providers.List(bg, &providerv1.ListRequest{Profile: profile})
			}()
			wg.Wait()
			update(func(s *libraryState) {
				if s.Profile != profile {
					return
				}
				s.Loaded = true
				if errs[0] == nil {
					s.Aliases = aliases.GetAliases()
				}
				if errs[1] == nil {
					s.Commands = commands.GetCommands()
				}
				if errs[2] == nil {
					s.Personalities = personalities.GetPersonalities()
				}
				if errs[3] == nil {
					s.Providers = providers.GetProviders()
				}
				for _, err := range errs {
					if err != nil {
						s.Err = rt.DescribeError(err).Message
						break
					}
				}
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		update(func(s *libraryState) { *s = libraryState{Rev: s.Rev, Profile: profile} })
		reload()
		return nil
	}, state.On(p.Runtime, profile))

	// Sync tab and close any open form or remove prompt when the caller switches tabs externally.
	state.UseEffect(c, func() state.Cleanup {
		setTab(p.Tab)
		update(func(s *libraryState) { s.Form, s.Remove, s.Err = nil, "", "" })
		return nil
	}, state.On(p.Tab))

	// Fire deferred notices after returning to the main list modal so modalToastGuard doesn't clear them on mount.
	state.UseEffect(c, func() state.Cleanup {
		if snap.Form == nil && snap.Remove == "" && snap.PendingNotice != "" {
			msg := snap.PendingNotice
			update(func(s *libraryState) { s.PendingNotice = "" })
			notice(msg)
		}
		return nil
	}, state.On(snap.Form == nil, snap.Remove == "", snap.PendingNotice))

	closeForm := func() {
		update(func(s *libraryState) { s.Form, s.Err = nil, "" })
	}

	save := func() {
		cur := storeRef.Current.Get()
		if cur.Form == nil || cur.Busy || svcs == nil || svcs.Agent == nil {
			return
		}
		f := *cur.Form
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(f.Name), "/"))
		if !f.Edit && libraryHas(cur, tab, name) {
			update(func(s *libraryState) { s.Err = name + " already exists" })
			return
		}
		clearingKey := tab == LibraryAliases && f.Edit && f.HasKey && f.ClearKey && strings.TrimSpace(f.APIKey) == ""
		if clearingKey && strings.TrimSpace(f.Model) == "" {
			update(func(s *libraryState) { s.Err = "Model alias " + name + " requires a model." })
			return
		}
		update(func(s *libraryState) { s.Busy, s.Err = true, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			var (
				err           error
				pendingNotice string
			)
			switch tab {
			case LibraryCommands:
				_, err = svcs.Agent.SaveQuickCommand(bg, &agentv1.SaveQuickCommandRequest{Profile: profile, Command: &agentv1.QuickCommand{
					Name: f.Name, Type: f.Kind, Command: f.Command, Description: f.Description,
				}})
			case LibraryPersonalities:
				_, err = svcs.Agent.SavePersonality(bg, &agentv1.SavePersonalityRequest{Profile: profile, Personality: &agentv1.Personality{
					Name: f.Name, Description: f.Description, SystemPrompt: f.Prompt, Tone: f.Tone, Style: f.Style,
				}})
			default:
				if clearingKey {
					_, err = svcs.Agent.RemoveAlias(bg, &agentv1.RemoveAliasRequest{Profile: profile, Name: f.Name})
				}
				var resp *agentv1.SaveAliasResponse
				if err == nil {
					resp, err = svcs.Agent.SaveAlias(bg, &agentv1.SaveAliasRequest{Profile: profile, Alias: &agentv1.ModelAlias{
						Name: f.Name, Model: f.Model, Provider: f.Provider, BaseUrl: f.BaseURL, ApiKey: f.APIKey, KeyEnv: f.KeyEnv,
					}})
				}
				if err == nil && f.HasKey && !resp.GetAlias().GetHasApiKey() {
					pendingNotice = "API key cleared for " + name
				}
			}
			update(func(s *libraryState) {
				if s.Profile != profile {
					return
				}
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Form = nil
				if pendingNotice != "" {
					s.PendingNotice = pendingNotice
				}
			})
			if err != nil {
				return
			}
			reload()
			if tab == LibraryCommands {
				p.Runtime.RefreshSlashCommands()
			}
		}()
	}

	remove := func(name string) {
		update(func(s *libraryState) { s.Remove, s.Err = "", "" })
		if svcs == nil || svcs.Agent == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			var removed bool
			var err error
			switch tab {
			case LibraryCommands:
				var resp *agentv1.RemoveQuickCommandResponse
				resp, err = svcs.Agent.RemoveQuickCommand(bg, &agentv1.RemoveQuickCommandRequest{Profile: profile, Name: name})
				removed = resp.GetRemoved()
			case LibraryPersonalities:
				var resp *agentv1.RemovePersonalityResponse
				resp, err = svcs.Agent.RemovePersonality(bg, &agentv1.RemovePersonalityRequest{Profile: profile, Name: name})
				removed = resp.GetRemoved()
			default:
				var resp *agentv1.RemoveAliasResponse
				resp, err = svcs.Agent.RemoveAlias(bg, &agentv1.RemoveAliasRequest{Profile: profile, Name: name})
				removed = resp.GetRemoved()
			}
			if err != nil {
				notice(rt.DescribeError(err).Message)
			} else if !removed {
				notice(name + " was already removed")
			}
			reload()
			if tab == LibraryCommands {
				p.Runtime.RefreshSlashCommands()
			}
		}()
	}

	noun := "model alias"
	switch tab {
	case LibraryCommands:
		noun = "quick command"
	case LibraryPersonalities:
		noun = "personality"
	}

	if name := snap.Remove; name != "" {
		message := "This removes " + name + " from this profile's model aliases."
		shown := name
		switch tab {
		case LibraryCommands:
			shown = "/" + name
			message = "This removes " + shown + " from this profile's quick commands."
		case LibraryPersonalities:
			message = "This removes " + name + " from this profile. If it is the current personality, that setting is cleared."
		}
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "library-rm-confirm",
			Title:        "Remove " + shown + "?",
			Message:      message,
			ConfirmLabel: "Remove",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { update(func(s *libraryState) { s.Remove = "" }) },
			OnConfirm:    func() { remove(name) },
		})
	}

	var errPanel element.Node
	if snap.Err != "" {
		errPanel = kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		)
	}

	if snap.Form != nil {
		title := "Add " + noun
		if snap.Form.Edit {
			title = "Edit " + noun
		}
		body := renderLibraryForm(t, tab, *snap.Form, snap.Providers, setForm, save)
		if errPanel != nil {
			body = append(body, errPanel)
		}
		var dlgHeight style.Dimension
		var content element.Node = component.Col(component.Props{Width: style.Full, Gap: 1}, body...)
		if vp.H < kit.RoomyFrom {
			dlgHeight = sessionDialogHeight(vp)
			content = kit.ScrollBody(false, body...)
		}
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "library-form",
			Title:    title,
			MaxWidth: 72,
			Height:   dlgHeight,
			OnClose:  closeForm,
			Actions: []element.Node{
				kit.SecondaryBtn("library-form-cancel", "Cancel", style.ToneAuto, closeForm),
				kit.PrimaryBtn("library-form-save", "Save", style.Primary, save),
			},
		}, content)
	}

	openForm := func(f libraryForm) {
		update(func(s *libraryState) { s.Form, s.Err = &f, "" })
	}
	rowActions := func(name string, f libraryForm) []element.Node {
		return []element.Node{
			kit.SecondaryBtn("library-edit-"+name, "Edit", style.ToneAuto, func() { openForm(f) }),
			kit.SecondaryBtn("library-rm-"+name, "Remove", style.Danger, func() {
				update(func(s *libraryState) { s.Remove = name })
			}),
		}
	}

	var rows []element.Node
	emptyTitle, emptyHint := "No model aliases", "Short names for models, used with /model"
	switch tab {
	case LibraryCommands:
		emptyTitle, emptyHint = "No quick commands", "Slash commands that run a shell command or another slash command"
		for _, q := range snap.Commands {
			kind := "Shell command"
			if q.GetType() == "alias" {
				kind = "Slash command"
			}
			desc := q.GetCommand()
			if q.GetDescription() != "" {
				desc = q.GetDescription() + " · " + desc
			}
			rows = append(rows, kit.ListRow(t, "/"+q.GetName(), kind, desc, rowActions(q.GetName(), libraryForm{
				Edit: true, Name: q.GetName(), Kind: q.GetType(), Command: q.GetCommand(), Description: q.GetDescription(),
			})...))
		}
	case LibraryPersonalities:
		emptyTitle, emptyHint = "No personalities", "Saved instructions, tone and style, used with /personality"
		for _, ps := range snap.Personalities {
			desc := ps.GetDescription()
			if desc == "" {
				desc = libraryFirstLine(ps.GetSystemPrompt())
			}
			var meta []string
			for _, s := range []string{ps.GetTone(), ps.GetStyle()} {
				if s != "" {
					meta = append(meta, s)
				}
			}
			rows = append(rows, kit.ListRow(t, ps.GetName(), strings.Join(meta, " · "), desc, rowActions(ps.GetName(), libraryForm{
				Edit: true, Name: ps.GetName(), Description: ps.GetDescription(), Prompt: ps.GetSystemPrompt(), Tone: ps.GetTone(), Style: ps.GetStyle(),
			})...))
		}
	default:
		for _, a := range snap.Aliases {
			desc := a.GetModel()
			if a.GetBaseUrl() != "" {
				desc += " · " + a.GetBaseUrl()
			}
			meta := a.GetProvider()
			if a.GetHasApiKey() || a.GetKeyEnv() != "" {
				key := "API key"
				if a.GetKeyEnv() != "" {
					key = a.GetKeyEnv()
				}
				if meta != "" {
					meta += " · "
				}
				meta += key
			}
			rows = append(rows, kit.ListRow(t, a.GetName(), meta, desc, rowActions(a.GetName(), libraryForm{
				Edit: true, Name: a.GetName(), HasKey: a.GetHasApiKey(), Model: a.GetModel(), Provider: a.GetProvider(),
				BaseURL: a.GetBaseUrl(), KeyEnv: a.GetKeyEnv(),
			})...))
		}
	}

	tabs := kit.SegmentedBar("library-tab", []kit.SegmentOption{
		{Label: "Model aliases", Value: LibraryAliases},
		{Label: "Quick commands", Value: LibraryCommands},
		{Label: "Personalities", Value: LibraryPersonalities},
	}, tab, func(next string) {
		setTab(next)
		update(func(s *libraryState) { s.Err = "" })
	})
	var body []element.Node
	if errPanel != nil {
		body = append(body, errPanel)
	}
	if !snap.Loaded {
		body = append(body, kit.LoadingRow(t, "Loading..."))
	} else if len(rows) > 0 {
		body = append(body, kit.GroupCard(t, "", "", nil, rows...))
	} else if snap.Err == "" {
		body = append(body, kit.EmptyState(t, emptyTitle, emptyHint, nil))
	}

	dlgHeight := sessionDialogHeight(vp)
	if vp.H >= kit.RoomyFrom {
		dlgHeight = style.Cells(min(vp.H-8, 28))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "library-dialog",
		Title:     "Aliases, commands and personalities",
		Subtitle:  "Profile " + profile,
		SubHeader: tabs,
		MaxWidth:  76,
		Height:    dlgHeight,
		OnClose:   p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("library-close", "Close", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("library-add", "Add "+noun, style.Primary, func() { openForm(libraryForm{Kind: "exec"}) }),
		},
	}, kit.KeyedScrollBody("library-"+tab, false, body...))
})

func libraryHas(s libraryState, tab, name string) bool {
	switch tab {
	case LibraryCommands:
		for _, q := range s.Commands {
			if q.GetName() == name {
				return true
			}
		}
	case LibraryPersonalities:
		for _, ps := range s.Personalities {
			if ps.GetName() == name {
				return true
			}
		}
	default:
		for _, a := range s.Aliases {
			if a.GetName() == name {
				return true
			}
		}
	}
	return false
}

func libraryFirstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func renderLibraryForm(t style.Theme, tab string, f libraryForm, providers []*providerv1.Provider, setForm func(func(*libraryForm)), save func()) []element.Node {
	label := func(name string, control element.Node) element.Node {
		return component.Col(component.Props{Width: style.Full, FlexShrink: style.Off, Gap: 0},
			component.Text(name, style.Style{FG: t.FGSecondary}),
			control,
		)
	}
	input := func(id, name, value, placeholder string, focus bool, mask rune, set func(*libraryForm, string)) element.Node {
		return label(name, component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        "library-" + id,
						Width:     style.Full,
						Material:  style.Panel,
						Elevation: style.Flat,
						AutoFocus: focus,
						Disabled:  id == "name" && f.Edit,
					},
					Value: state.Bind(value, func(v string) { setForm(func(n *libraryForm) { set(n, v) }) }),
				},
				Placeholder: placeholder,
				OnSubmit:    func(string) { save() },
			},
			Mask: mask,
		}))
	}
	area := func(id, name, value, placeholder string, maxRows int, focus bool, set func(*libraryForm, string)) element.Node {
		return label(name, kit.AutoTextArea(kit.AutoTextAreaProps{
			ID:            "library-" + id,
			Value:         state.Bind(value, func(v string) { setForm(func(n *libraryForm) { set(n, v) }) }),
			Placeholder:   placeholder,
			MinRows:       1,
			MaxRows:       maxRows,
			SubmitOnEnter: true,
			AutoFocus:     focus,
			InModal:       true,
			OnSubmit:      func(string) { save() },
		}))
	}
	pair := func(a, b element.Node) element.Node {
		return component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, a),
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, b),
		)
	}

	setName := func(n *libraryForm, v string) { n.Name = v }
	setDesc := func(n *libraryForm, v string) { n.Description = v }

	switch tab {
	case LibraryCommands:
		cmdLabel, cmdHint := "Shell command", "git status --short"
		if f.Kind == "alias" {
			cmdLabel, cmdHint = "Slash command", "/model fast"
		}
		return []element.Node{
			input("name", "Name", f.Name, "gs", !f.Edit, 0, setName),
			kit.SegmentedBar("library-kind", []kit.SegmentOption{
				{Label: "Shell command", Value: "exec"},
				{Label: "Slash command", Value: "alias"},
			}, f.Kind, func(v string) { setForm(func(n *libraryForm) { n.Kind = v }) }),
			kit.Hairline(t, 1),
			area("command", cmdLabel, f.Command, cmdHint, 5, f.Edit, func(n *libraryForm, v string) { n.Command = v }),
			area("description", "Description (optional)", f.Description, "", 4, false, setDesc),
		}

	case LibraryPersonalities:
		return []element.Node{
			input("name", "Name", f.Name, "calm", !f.Edit, 0, setName),
			area("description", "Description (optional)", f.Description, "", 4, false, setDesc),
			label("Instructions", component.TextArea(component.TextAreaProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        "library-prompt",
							Width:     style.Full,
							Material:  style.Panel,
							Elevation: style.Flat,
							AutoFocus: f.Edit,
						},
						Value: state.Bind(f.Prompt, func(v string) { setForm(func(n *libraryForm) { n.Prompt = v }) }),
					},
					OnSubmit: func(string) { save() },
				},
				Rows:    4,
				MaxRows: 10,
			})),
			pair(
				input("tone", "Tone", f.Tone, "warm", false, 0, func(n *libraryForm, v string) { n.Tone = v }),
				input("style", "Style", f.Style, "short sentences", false, 0, func(n *libraryForm, v string) { n.Style = v }),
			),
		}
	}

	choices := []component.Choice[string]{{Item: component.Item{Label: "Active provider"}}}
	listed := f.Provider == ""
	for _, pr := range providers {
		name := pr.GetName()
		shown := pr.GetDisplayName()
		if shown == "" {
			shown = name
		} else if !strings.EqualFold(shown, name) {
			shown += " (" + name + ")"
		}
		listed = listed || name == f.Provider
		choices = append(choices, component.Choice[string]{Item: component.Item{Label: shown}, Value: name})
	}
	if !listed {
		choices = append(choices, component.Choice[string]{Item: component.Item{Label: f.Provider}, Value: f.Provider})
	}

	keyHint := "Optional"
	if f.HasKey {
		if f.ClearKey && strings.TrimSpace(f.APIKey) == "" {
			keyHint = "Will be cleared on save"
		} else {
			keyHint = "Saved, leave empty to keep"
		}
	}
	fields := []element.Node{
		pair(
			input("name", "Name", f.Name, "fast", !f.Edit, 0, setName),
			label("Provider", component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "library-provider", Width: style.Full, Material: style.Panel, Elevation: style.Flat},
					Value: state.Bind(f.Provider, func(v string) { setForm(func(n *libraryForm) { n.Provider = v }) }),
				},
				Choices: component.Choices[string]{Options: choices},
			})),
		),
		input("model", "Model", f.Model, "Model ID", f.Edit, 0, func(n *libraryForm, v string) { n.Model = v }),
		input("base-url", "Base URL", f.BaseURL, "Optional", false, 0, func(n *libraryForm, v string) { n.BaseURL = v }),
		pair(
			input("api-key", "API key", f.APIKey, keyHint, false, '•', func(n *libraryForm, v string) {
				n.APIKey = v
				if strings.TrimSpace(v) != "" {
					n.ClearKey = false
				}
			}),
			input("key-env", "Key variable", f.KeyEnv, "Optional", false, 0, func(n *libraryForm, v string) { n.KeyEnv = v }),
		),
	}
	if f.Edit && f.HasKey {
		fields = append(fields, component.Checkbox(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{
					ID:         "library-clear-key",
					Label:      "Clear saved API key",
					Disabled:   strings.TrimSpace(f.APIKey) != "",
					FlexShrink: style.Off,
				},
				Value: state.Bind(f.ClearKey, func(v bool) { setForm(func(n *libraryForm) { n.ClearKey = v }) }),
			},
		}))
	}
	return fields
}
