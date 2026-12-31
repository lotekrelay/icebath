package knobs

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// rotation is the account that stands for taking the accounts in turn, as SetAccountRequest names it.
const rotation = "@rotate"

// choice is a row of a picker.
type choice struct {
	group string
	title string
	about string
	end   string // Facts at the end of the row, such as a price.
	words string // More words the filter finds it by.
	off   string // Why it cannot be chosen, empty when it can.
	pick  pick
}

func (c choice) key() string {
	if c.pick.clear {
		return "default"
	}
	return c.group + "\x00" + c.pick.provider + "\x00" + c.pick.value
}

func (c choice) holds(words []string) bool {
	text := strings.ToLower(c.title + " " + c.about + " " + c.group + " " + c.end + " " + c.words)
	return !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
}

// scope is how far a choice may go, with the value that holds there now.
type scope struct {
	reach reach
	title string
	now   string
}

// scopes returns how far a choice of a knob may go, this conversation first.
func (f facts) scopes(k knob) []scope {
	all := []scope{{here, "This conversation", f.now(k)}}
	switch k {
	case model:
		all = append(all, scope{once, "Only the next reply", f.knobs.GetModelOnce()}, scope{global, "New ones too", f.now(k)})
	case effort:
		if name := f.knobs.GetModel(); name != "" {
			all = append(all, scope{always, "Always with this model", f.knobs.GetModelEffort()})
		}
		all = append(all, scope{profile, "New conversations", profiled(f.setting(k))})
	case speed:
		all = append(all, scope{global, "New ones too", f.now(k)})
	case mixture, busy, edits:
		all = append(all, scope{profile, "New conversations", profiled(f.setting(k))})
	}
	return all
}

// title returns what the server calls a knob, and its description.
func (f facts) title(k knob) (title, about string) {
	switch k {
	case model:
		return "Model", "The model that answers."
	case account:
		return "Account", "The account of " + f.knobs.GetProviderTitle() + " that pays for the replies."
	case limit:
		return "Account limit", "What happens when the account reaches its limit."
	case approvals:
		return "Ask before commands", f.setting(k).GetDescription() // The server's title is one word, which its section explains.
	case edits:
		return "Ask before edits", f.setting(k).GetDescription()
	}
	s := f.setting(k)
	return s.GetTitle(), s.GetDescription()
}

// choices returns what the server offers for a knob whose choices come with its setting.
func (f facts) choices(k knob, to reach) []choice {
	var all []choice
	add := func(value, title, about, badge string, off bool) {
		one := choice{title: title, about: about, end: badge, pick: pick{knob: k, value: value, reach: to}}
		if off {
			one.off = "Not available"
		}
		all = append(all, one)
	}
	s := f.setting(k)
	switch k {
	case effort:
		if to == profile {
			for _, o := range s.GetOptions() {
				add(o.GetValue(), o.GetTitle(), o.GetDescription(), o.GetBadge(), o.GetUnavailable())
			}
			break
		}
		for _, value := range f.knobs.GetEfforts() {
			add(value, titled(s, value), described(s, value), "", false)
		}
	case mixture:
		add("", "None", "The model of the conversation answers alone", "", false)
		for _, o := range s.GetOptions() {
			add(o.GetValue(), o.GetTitle(), o.GetDescription(), o.GetBadge(), o.GetUnavailable())
		}
	case edits:
		strict := editsFrom(s)
		for _, o := range s.GetOptions() {
			if to == here && !slices.Contains(strict, o.GetValue()) {
				continue // The profile may hold it, and SetEdits gives it to no conversation.
			}
			add(o.GetValue(), o.GetTitle(), o.GetDescription(), o.GetBadge(), o.GetUnavailable())
			if one := &all[len(all)-1]; to == profile && !slices.Contains(strict, o.GetValue()) || widens(f.held(edits, to), o.GetValue(), strict) {
				one.pick.ask = o.GetTitle() + ": " + o.GetDescription()
			}
		}
	case approvals:
		var strict []string
		for _, o := range f.rule.GetSessionChoices() {
			if o.GetValue() != "" {
				strict = append(strict, o.GetValue())
			}
		}
		for _, o := range f.rule.GetSessionChoices() {
			title, about, next := o.GetTitle(), o.GetAbout(), o.GetValue()
			if next == "" {
				next = profiled(s)
				about += ", which is " + titled(s, next)
			}
			add(o.GetValue(), title, about, "", false)
			if widens(f.rule.GetEffectiveMode(), next, strict) {
				all[len(all)-1].pick.ask = title + ": " + about
			}
		}
	default:
		for _, o := range s.GetOptions() {
			add(o.GetValue(), o.GetTitle(), o.GetDescription(), o.GetBadge(), o.GetUnavailable())
		}
	}
	return all
}

// held returns the value in force at a reach.
func (f facts) held(k knob, at reach) string {
	for _, s := range f.scopes(k) {
		if s.reach == at {
			return s.now
		}
	}
	return ""
}

// editsFrom returns the policies for file edits a conversation can be given, as SetEditsRequest names them, strictest first.
func editsFrom(s *configv1.Setting) []string {
	var all []string
	for _, o := range s.GetOptions() {
		if o.GetValue() != "off" {
			all = append(all, o.GetValue())
		}
	}
	return all
}

func described(s *configv1.Setting, value string) string {
	for _, o := range s.GetOptions() {
		if o.GetValue() == value {
			return o.GetDescription()
		}
	}
	return ""
}

// clearing returns the choice that takes the conversation's own value back, and false when there is none to take back.
func (f facts) clearing(k knob, to reach) (choice, bool) {
	back := choice{title: "Use the default", about: "Take back what was chosen for this conversation", pick: pick{knob: k, clear: true, reach: here}}
	switch {
	case k == approvals || k == personality:
		return choice{}, false // The server lists it among the choices.
	case to == always && f.knobs.GetModelEffort() != "":
		back.about, back.pick.reach = "Forget the effort kept for "+f.knobs.GetModel(), always
		return back, true
	case to != here || !f.own(k) && !(k == model && f.knobs.GetModelOnce() != ""):
		return choice{}, false
	case k == account || k == limit:
		back.about, back.pick.provider = "Let "+f.knobs.GetProviderTitle()+" choose the account and what happens at its limit", f.provider()
	case k == edits:
		if strict := editsFrom(f.setting(k)); widens(f.now(k), profiled(f.setting(k)), strict) || !slices.Contains(strict, profiled(f.setting(k))) {
			back.pick.ask = titled(f.setting(k), profiled(f.setting(k))) + ": " + described(f.setting(k), profiled(f.setting(k)))
		}
	}
	return back, true
}

// shelf is what a picker reads from the providers.
type shelf struct {
	choices  []choice
	closed   int      // The providers that need connecting first.
	troubles []string // Why the models of a provider could not be listed.
}

// readModels lists the models of every connected provider. The provider asks its service for a new list when anew is set.
func readModels(ctx context.Context, conn link.Conn, profileName string, anew bool) (shelf, error) {
	var out shelf
	providers := providerv1connect.NewProviderServiceClient(conn)
	listed, err := providers.List(ctx, &providerv1.ListRequest{Profile: profileName})
	if err != nil {
		return out, err
	}
	for _, p := range listed.GetProviders() {
		if !p.GetReady() || p.GetDisabled() {
			if p.GetGroup() == providerv1.ProviderGroup_PROVIDER_GROUP_NOT_CONNECTED {
				out.closed++
			}
			continue
		}
		if p.GetHidden() {
			continue
		}
		got, err := providers.Models(ctx, &providerv1.ModelsRequest{Provider: p.GetName(), Profile: profileName, Refresh: anew, Cached: !anew})
		if err != nil {
			out.troubles = append(out.troubles, "The models of "+p.GetDisplayName()+" could not be listed. "+link.Sentence(err))
			continue
		}
		if got.GetUnlisted() != "" {
			out.troubles = append(out.troubles, p.GetDisplayName()+": "+got.GetUnlisted())
		}
		details := map[string]*providerv1.Model{}
		for _, m := range got.GetDetails() {
			details[m.GetId()] = m
		}
		for _, id := range got.GetModels() {
			one := shown(details[id])
			one.group, one.title, one.pick = p.GetDisplayName(), id, pick{knob: model, provider: p.GetName(), value: id}
			out.choices = append(out.choices, one)
		}
	}
	return out, nil
}

// shown describes a model in the row of a picker.
func shown(m *providerv1.Model) choice {
	var about, end []string
	if m.GetTitle() != "" && m.GetTitle() != m.GetId() {
		about = append(about, m.GetTitle())
	}
	if m.GetNote() != "" {
		about = append(about, m.GetNote())
	}
	if m.GetDeprecated() && !strings.Contains(m.GetNote(), "deprecated") {
		about = append(about, "deprecated")
	}
	if m.GetTrains() && !strings.Contains(m.GetNote(), "train") {
		about = append(about, "may train on what you send")
	}
	if at := m.GetLimitedUntil(); at != nil {
		about = append(about, "limited until "+at.AsTime().Local().Format(time.TimeOnly))
	}
	if m.GetAbilities() != "" {
		about = append(about, m.GetAbilities())
	}
	if m.GetInputPrice() != "" && m.GetOutputPrice() != "" {
		end = append(end, "$"+m.GetInputPrice()+" / $"+m.GetOutputPrice())
	}
	if m.GetContext() > 0 {
		end = append(end, tokens(m.GetContext()))
	}
	return choice{about: strings.Join(about, ", "), end: strings.Join(end, "  "), words: m.GetDescription() + " " + m.GetCanonical()}
}

// readShortcuts lists the profile's names for models. One without a provider stands for a model of the provider in force.
func readShortcuts(ctx context.Context, conn link.Conn, profileName, provider string) ([]choice, error) {
	listed, err := agentv1connect.NewAgentServiceClient(conn).Aliases(ctx, &agentv1.AliasesRequest{Profile: profileName})
	var all []choice
	for _, a := range listed.GetAliases() {
		one := choice{group: "Shortcuts", title: a.GetName(), about: a.GetModel(), pick: standsFor(a, provider)}
		if a.GetProvider() != "" {
			one.about += " on " + a.GetProvider()
		}
		if a.GetBaseUrl() != "" {
			one.about = a.GetModel() + " at " + a.GetBaseUrl()
		}
		all = append(all, one)
	}
	return all, err
}

// standsFor returns the choice a shortcut stands for, with the provider in force when it names none. The server finds the address and the
// key of one with an address of its own by the shortcut's name.
func standsFor(a *agentv1.ModelAlias, provider string) pick {
	if a.GetBaseUrl() != "" {
		return pick{knob: model, value: a.GetName()}
	}
	return pick{knob: model, provider: cmp.Or(a.GetProvider(), provider), value: a.GetModel()}
}

// readAccounts lists the accounts of a provider with the way to take them in turn, or for limit what can happen when one runs out.
func readAccounts(ctx context.Context, conn link.Conn, profileName, provider string, k knob) (shelf, error) {
	var out shelf
	key := "providers." + provider + ".account"
	if k == limit {
		key = "providers." + provider + ".on_exhausted"
	}
	got, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: key, Profile: profileName})
	if err != nil {
		return out, err
	}
	for _, o := range got.GetSetting().GetOptions() {
		if k == limit || o.GetValue() == rotation {
			out.choices = append(out.choices, choice{title: o.GetTitle(), about: o.GetDescription(), pick: pick{knob: k, provider: provider, value: o.GetValue()}})
		}
	}
	if k == limit {
		return out, nil
	}
	listed, err := providerv1connect.NewProviderServiceClient(conn).List(ctx, &providerv1.ListRequest{Profile: profileName})
	if err != nil {
		return out, err
	}
	for _, p := range listed.GetProviders() {
		if p.GetName() != provider {
			continue
		}
		for _, a := range p.GetAccounts() {
			one := choice{title: a.GetTitle(), about: cmp.Or(a.GetTrouble(), a.GetState()), end: a.GetIdentity(), words: a.GetStanding(), pick: pick{knob: k, provider: provider, value: a.GetName()}}
			out.choices = append(out.choices, one)
		}
	}
	return out, nil
}
