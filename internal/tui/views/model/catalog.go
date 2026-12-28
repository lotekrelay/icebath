package model

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// catalog lists every model from the profile's providers.
type catalog struct {
	providers []*providerv1.Provider // The profile's providers, in the server's order
	models    []offer                // The models, grouped by provider
	notes     []string               // Why a provider's list is incomplete
	waiting   int                    // Number of providers that have not answered yet
}

// offer is a provider's model.
type offer struct {
	provider *providerv1.Provider
	model    *providerv1.Model
}

// key returns the offer's identity, in the same form that model lists use.
func (o offer) key() string {
	return o.provider.GetName() + ":" + o.model.GetId()
}

// matches reports whether the model's names, description and other details contain every one of words.
func (o offer) matches(words []string) bool {
	all := strings.ToLower(strings.Join([]string{
		o.model.GetId(), o.model.GetTitle(), o.model.GetCanonical(), o.model.GetDescription(), o.model.GetNote(), o.model.GetAbilities(),
		o.provider.GetDisplayName(), o.provider.GetName(),
	}, " "))
	for _, w := range words {
		if !strings.Contains(all, w) {
			return false
		}
	}
	return true
}

// useCatalog keeps the models from all providers. Each provider's models show when it answers. When fetched is above zero, the providers
// are asked for new lists.
func useCatalog(c *state.Ctx, fetched int) kit.Query[*catalog] {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(*catalog)) error {
		listed, err := providers(env).List(ctx, &providerv1.ListRequest{})
		if err != nil {
			return err
		}
		all := listed.GetProviders()
		var asked []int
		for i, p := range all {
			if p.GetUsable() && !p.GetHidden() {
				asked = append(asked, i)
			}
		}
		var mu sync.Mutex
		answers, notes, waiting := make([][]offer, len(all)), make([]string, len(all)), len(asked)
		tell := func() {
			emit(&catalog{
				providers: all, models: slices.Concat(answers...), waiting: waiting,
				notes: slices.DeleteFunc(slices.Clone(notes), func(n string) bool { return n == "" }),
			})
		}
		tell()
		var group sync.WaitGroup
		for _, i := range asked {
			group.Go(func() {
				answer, err := providers(env).Models(ctx, &providerv1.ModelsRequest{Provider: all[i].GetName(), Refresh: fetched > 0})
				if ctx.Err() != nil {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				waiting--
				answers[i] = offers(all[i], answer.GetDetails())
				if why := cmp.Or(kit.Said(err), answer.GetUnlisted()); why != "" {
					notes[i] = all[i].GetDisplayName() + ": " + why
				}
				tell()
			})
		}
		group.Wait()
		return nil
	}, fetched)
}

// offers returns the provider's models that the user can choose: the models selected for it, or its whole list, and always its default
// model.
func offers(p *providerv1.Provider, listed []*providerv1.Model) []offer {
	var out []offer
	has := map[string]bool{}
	for _, m := range listed {
		if len(p.GetModels()) == 0 || slices.Contains(p.GetModels(), m.GetId()) || m.GetId() == p.GetDefaultModel() {
			out = append(out, offer{p, m})
			has[m.GetId()] = true
		}
	}
	for _, id := range append(slices.Clone(p.GetModels()), p.GetDefaultModel()) {
		if id != "" && !has[id] {
			out = append(out, offer{p, &providerv1.Model{Id: id}})
			has[id] = true
		}
	}
	return out
}

// find returns the offer for the session's model, or nil.
func (l *catalog) find(r *agentv1.ChatResponse) *offer {
	if l == nil {
		return nil
	}
	for i := range l.models {
		if o := &l.models[i]; o.provider.GetName() == r.GetProvider() && o.model.GetId() == r.GetModel() {
			return o
		}
	}
	return nil
}

// providerChoices returns the providers as options, starting with the usable ones.
func (l *catalog) providerChoices() []kit.Choice {
	if l == nil {
		return nil
	}
	var ready, rest []kit.Choice
	for _, p := range l.providers {
		o := kit.Choice{Value: p.GetName(), Label: p.GetDisplayName(), About: p.GetDescription()}
		if p.GetUsable() {
			ready = append(ready, o)
			continue
		}
		o.Badge = kit.T("Not connected")
		rest = append(rest, o)
	}
	return append(ready, rest...)
}

// modelChoices returns the models as options for a field that takes a model ID. A model from several providers is listed once.
func (l *catalog) modelChoices() []kit.Choice {
	if l == nil {
		return nil
	}
	var out []kit.Choice
	at := map[string]int{}
	for _, o := range l.models {
		id := o.model.GetId()
		if i, ok := at[id]; ok {
			out[i].About += ", " + o.provider.GetDisplayName()
			continue
		}
		at[id] = len(out)
		out = append(out, kit.Choice{Value: id, About: o.provider.GetDisplayName()})
	}
	return out
}
