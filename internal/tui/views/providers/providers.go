// Package providers has the views for model providers and for everything else the server signs in to. They show the configured providers
// with their accounts, models, limits, timeouts and usage, the kinds of provider that can be added, every sign-in with its state, and
// the sign-in proxy, which lets other programs use a provider's sign-in.
package providers

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/timestamppb"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// View IDs.
const (
	viewProviders = "providers"
	viewSignIns   = "signin"
	viewProxy     = "signin-proxy"
)

// Views returns the package's views.
func Views() []kit.View {
	group := kit.T("Models")
	return []kit.View{
		{
			ID: viewProviders, Title: kit.T("Providers"), Group: group,
			About:    kit.T("Add model providers and connect your accounts"),
			Aliases:  []string{"connect"},
			Keywords: []string{"model", "account", "api key", "limit", "usage", "timeout", "retired"},
			Render: func(arg string) element.Node {
				profile, rest := profileOf(arg)
				return root(rootProps{profile: profile, arg: rest})
			},
		},
		{
			ID: viewSignIns, Title: kit.T("Sign-ins"), Group: group,
			About:    kit.T("See and manage every sign-in on the server"),
			Aliases:  []string{"login", "logins"},
			Keywords: []string{"sign in", "sign out", "oauth", "account", "mcp", "extension"},
			Render: func(arg string) element.Node {
				profile, rest := profileOf(arg)
				return signIns(rootProps{profile: profile, arg: rest})
			},
		},
		{
			ID: viewProxy, Title: kit.T("Sign-in proxy"), Group: group,
			About:    kit.T("Let other programs on this computer use a provider's sign-in"),
			Keywords: []string{"proxy", "openai", "address", "upstream"},
			Render: func(arg string) element.Node {
				profile, _ := profileOf(arg)
				return proxy(rootProps{profile: profile})
			},
		},
	}
}

// profileOf splits a leading profile name from an argument, as in "@work words".
func profileOf(arg string) (profile, rest string) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "@") {
		return "", arg
	}
	profile, rest, _ = strings.Cut(arg[1:], " ")
	return profile, strings.TrimSpace(rest)
}

// rootProps are a view's props: the profile to show, and the rest of the view's argument. An empty profile means the window's profile.
type rootProps struct {
	profile string
	arg     string
}

// Tab IDs for the providers view and for a provider's page.
const (
	tabList     = "list"
	tabAdd      = "add"
	tabLimits   = "limits"
	tabRetired  = "retired"
	tabOverview = "overview"
	tabAccounts = "accounts"
	tabModels   = "models"
	tabTimeouts = "timeouts"
	tabUsage    = "usage"
)

// place is the part of the providers view that an argument opens.
type place struct {
	tab      string // The view's tab
	words    string // Filter text for the providers or the kinds
	provider string // Provider to open
	part     string // The provider page's tab
}

// verbs maps each /providers verb to the tab on a provider's page that covers the same task.
var verbs = map[string]string{
	"address": tabOverview, "enable": tabOverview, "disable": tabOverview, "connect": tabAccounts, "accounts": tabAccounts,
	"load": tabModels, "unload": tabModels, "models": tabModels, "timeouts": tabTimeouts, "limits": tabLimits, "usage": tabUsage,
}

// parse reads the /providers argument. A provider's name opens its page, and a verb opens the tab that covers the same task. Any other
// words filter the providers, or the kinds to add if no provider matches.
func parse(arg string, listed []*providerv1.Provider) place {
	words := strings.Fields(arg)
	if len(words) == 0 {
		return place{tab: tabList}
	}
	if p := named(listed, arg); p != nil {
		return place{tab: tabList, provider: p.GetName(), part: tabOverview}
	}
	verb, rest := strings.ToLower(words[0]), strings.Join(words[1:], " ")
	switch part := verbs[verb]; {
	case verb == "add" || verb == "connect" && rest == "":
		return place{tab: tabAdd, words: rest}
	case verb == "retired" && rest == "":
		return place{tab: tabRetired}
	case verb == "limits" && rest == "":
		return place{tab: tabLimits}
	case part != "" && rest != "":
		if p := named(listed, words[1]); p != nil {
			return place{tab: tabList, provider: p.GetName(), part: part}
		}
		if p := named(listed, rest); p != nil {
			return place{tab: tabList, provider: p.GetName(), part: part}
		}
		if verb == "connect" {
			return place{tab: tabAdd, words: words[1]}
		}
	}
	if len(narrowed(listed, arg)) == 0 {
		return place{tab: tabAdd, words: arg}
	}
	return place{tab: tabList, words: arg}
}

// named returns the provider with the given name or title, or nil.
func named(listed []*providerv1.Provider, name string) *providerv1.Provider {
	for _, p := range listed {
		if strings.EqualFold(p.GetName(), name) {
			return p
		}
	}
	for _, p := range listed {
		if strings.EqualFold(p.GetDisplayName(), name) {
			return p
		}
	}
	return nil
}

// narrowed returns the providers that match every word in words.
func narrowed(listed []*providerv1.Provider, words string) []*providerv1.Provider {
	if strings.TrimSpace(words) == "" {
		return listed
	}
	var out []*providerv1.Provider
	for _, p := range listed {
		all := append([]string{p.GetName(), p.GetDisplayName(), p.GetSpec(), p.GetDescription(), p.GetBaseUrl(), p.GetDefaultModel(), p.GetState()},
			p.GetAliases()...)
		for _, a := range p.GetAccounts() {
			all = append(all, a.GetTitle(), a.GetIdentity())
		}
		if holds(strings.Join(all, " "), words) {
			out = append(out, p)
		}
	}
	return out
}

// holds reports whether text contains every word in words, ignoring case.
func holds(text, words string) bool {
	text = strings.ToLower(text)
	return !slices.ContainsFunc(strings.Fields(strings.ToLower(words)), func(w string) bool { return !strings.Contains(text, w) })
}

// root is the providers view. It reads its argument after the providers have loaded.
var root = component.New(func(c *state.Ctx, props rootProps) element.Node {
	d := useDesk(c, props.profile)
	listed := useProviders(c, d)
	return kit.Load(listed, func(r *providerv1.ListResponse) element.Node {
		return parts(partsProps{desk: d, listed: r, arg: props.arg})
	})
})

type partsProps struct {
	desk
	listed *providerv1.ListResponse
	arg    string
}

// parts shows the page for the provider in the argument, or the view's tabs.
var parts = component.New(func(c *state.Ctx, props partsProps) element.Node {
	at, goTo := state.UseStateFunc(c, func() place { return parse(props.arg, props.listed.GetProviders()) })
	if at.provider != "" {
		home := func() { goTo(place{tab: tabList}) }
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{{Label: kit.T("All providers"), Key: "b", Do: home}}},
			providerPage(pageProps{desk: props.desk, name: at.provider, part: at.part, leave: home}))
	}
	return kit.Body(kit.BodyProps{About: props.about(kit.T("Your model providers and the accounts they use."))},
		kit.Tabs(at.tab,
			kit.Tab{ID: tabList, Label: kit.T("Providers"), Badge: count(len(props.listed.GetProviders())), Content: providerList(listProps{
				desk: props.desk, listed: props.listed, words: at.words,
			})},
			kit.Tab{ID: tabAdd, Label: kit.T("Add a provider"), Content: kinds(kindsProps{desk: props.desk, words: at.words})},
			kit.Tab{ID: tabLimits, Label: kit.T("Limits"), Content: limits(limitsProps{desk: props.desk, listed: props.listed.GetProviders()})},
			kit.Tab{ID: tabRetired, Label: kit.T("Retired models"), Content: retired(props.desk)},
		))
})

// count formats a number for a tab's badge. Zero returns an empty string, which hides the badge.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// yes returns "Yes" for true and an empty string for false.
func yes(is bool) string {
	if is {
		return kit.T("Yes")
	}
	return ""
}

// when formats a time with its date. A nil time returns an empty string.
func when(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.When(at.AsTime().Local())
}

// scroll stacks children in the remaining space and scrolls if they do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// stack stacks children. A child with kit.Fill gets the remaining space.
func stack(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// read makes a call for a view and repeats it whenever the desk reports a change. The previous answer stays until the next answer
// arrives, even while the whole client reloads after a sign-in, so that the components showing it keep their state.
func read[M any](c *state.Ctx, d desk, call func(ctx context.Context) (*M, error), deps ...any) kit.Query[*M] {
	about := fmt.Sprint(kit.UseProfile(c), "\x00", d.profile, "\x00", deps)
	q := kit.UseQuery(c, call, about)
	changes := state.Use(c, d.changed)
	seen := state.UseRef(c, changes)
	state.UseEffect(c, func() state.Cleanup {
		if seen.Current != changes {
			seen.Current = changes
			q.Reload()
		}
		return nil
	}, state.On(changes))
	last := state.UseRef(c, answer[M]{})
	if !q.Loaded && last.Current.about == about && last.Current.value != nil {
		q.Value, q.Loaded = last.Current.value, true
	}
	value, loaded := q.Value, q.Loaded
	state.UseEffect(c, func() state.Cleanup {
		if loaded {
			last.Current = answer[M]{about: about, value: value}
		}
		return nil
	}, state.On(about, value))
	return q
}

// answer is a call's last answer, with a key for the arguments that produced it.
type answer[M any] struct {
	about string
	value *M
}
