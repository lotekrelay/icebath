package model

import (
	"context"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// shortcutsTab lists the short names for models.
var shortcutsTab = component.New(func(c *state.Ctx, props modelsProps) element.Node {
	s, list := props.sight, props.list.Value
	env := s.env
	listed := kit.UseQuery(c, func(ctx context.Context) (*agentv1.AliasesResponse, error) {
		return agent(env).Aliases(ctx, &agentv1.AliasesRequest{})
	})
	useReload(c, listed.Reload, s.set)
	edit := func(a *agentv1.ModelAlias) { editShortcut(s, list, a, true, listed.Reload) }
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("A shortcut is a short name for a model that you can use with /model."),
		Actions: []kit.Action{{Label: kit.T("New shortcut"), Key: "a", Primary: true, Do: func() {
			editShortcut(s, list, &agentv1.ModelAlias{}, false, listed.Reload)
		}}},
	}, kit.Load(listed, func(r *agentv1.AliasesResponse) element.Node {
		return landed(len(r.GetAliases()) > 0, kit.Table(kit.TableProps[*agentv1.ModelAlias]{
			Label: kit.T("Shortcuts"), Items: r.GetAliases(), Key: (*agentv1.ModelAlias).GetName, Filter: len(r.GetAliases()) > 8,
			Empty: kit.T("There are no shortcuts."),
			Columns: []kit.Column[*agentv1.ModelAlias]{
				{Title: kit.T("Shortcut"), Width: 18, Text: (*agentv1.ModelAlias).GetName},
				{Title: kit.T("Model"), Width: style.Fr(2), Text: (*agentv1.ModelAlias).GetModel},
				{Title: kit.T("Provider"), Width: style.Fr(1), Text: func(a *agentv1.ModelAlias) string {
					return kit.Or(a.GetProvider(), kit.T("Current provider"))
				}},
				{Title: kit.T("Address and key"), Width: style.Fr(2), Quiet: true, Text: aliasRoute},
			},
			OnOpen: edit,
			Actions: func(a *agentv1.ModelAlias) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Use here"), Key: "u", Primary: true, Hidden: !s.own(), Run: func(ctx context.Context) error {
						return s.take(ctx, &agentv1.SetModelRequest{Model: a.GetName(), Reach: reachSession})
					}},
					{Label: kit.T("Next reply only"), Key: "o", Hidden: !s.own(), Run: func(ctx context.Context) error {
						return s.take(ctx, &agentv1.SetModelRequest{Model: a.GetName(), Reach: reachOnce})
					}},
					{Label: kit.T("Edit"), Key: "e", Do: func() { edit(a) }},
					{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
						Confirm: kit.T("Remove the shortcut %s? Its address and key will be deleted too.", a.GetName()),
						Run: func(ctx context.Context) error {
							answer, err := agent(env).RemoveAlias(ctx, &agentv1.RemoveAliasRequest{Name: a.GetName()})
							if err != nil {
								return err
							}
							gone(env, answer.GetRemoved(), kit.T("Shortcut removed"))
							listed.Reload()
							return nil
						}},
				}
			},
		}))
	}))
})

// gone shows a toast that something was removed, or that there was nothing to remove.
func gone(env *kit.Env, removed bool, title string) {
	if removed {
		env.Done(title)
		return
	}
	env.Notify(style.Warning, kit.T("There was nothing to remove"), "")
}

// aliasRoute returns a shortcut's own address and key source, if any.
func aliasRoute(a *agentv1.ModelAlias) string {
	key := ""
	switch {
	case a.GetHasApiKey():
		key = kit.T("a saved key")
	case a.GetKeyEnv() != "":
		key = kit.T("the key in %s", a.GetKeyEnv())
	}
	return joined(a.GetBaseUrl(), key)
}

// editShortcut asks for a shortcut's details and saves them. An existing shortcut keeps its name.
func editShortcut(s sight, list *catalog, a *agentv1.ModelAlias, there bool, done func()) {
	hide, title, key := []string{"has_api_key"}, kit.T("New shortcut"), kit.T("The key for that address. Leave it empty if you do not need a key.")
	if there {
		hide, title = append(hide, "name"), kit.T("Edit %s", a.GetName())
	}
	if a.GetHasApiKey() {
		key = kit.T("The key for that address. Leave it empty to keep the saved key.")
	}
	s.env.Ask(title, kit.FormProps{
		Message: a, Hide: hide, Yes: kit.T("Save"),
		Labels: map[string]string{
			"name": kit.T("Shortcut"), "model": kit.T("Model"), "provider": kit.T("Provider"), "base_url": kit.T("Address"),
			"api_key": kit.T("API key"), "key_env": kit.T("Key variable"),
		},
		Hints: map[string]string{
			"name":     kit.T("Lowercase letters, digits, hyphens and underscores, for example quick."),
			"model":    kit.T("The model's ID."),
			"provider": kit.T("If you leave it empty, the current provider runs the model."),
			"base_url": kit.T("Your own model server's address. If you leave it empty, the provider's address is used."),
			"api_key":  key,
			"key_env":  kit.T("The name of an environment variable that contains the key, instead of the key itself."),
		},
		Choices: map[string][]kit.Choice{"model": list.modelChoices(), "provider": list.providerChoices()},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := agent(s.env).SaveAlias(ctx, &agentv1.SaveAliasRequest{Alias: m.(*agentv1.ModelAlias)})
			if err == nil {
				s.env.Notify(style.Success, kit.T("Shortcut saved"),
					kit.T("/model %s switches to %s.", answer.GetAlias().GetName(), answer.GetAlias().GetModel()))
				done()
			}
			return err
		},
	})
}
