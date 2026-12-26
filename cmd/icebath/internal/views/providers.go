package views

import (
	"cmp"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// The parts of the providers view, each by its tab's ID.
const (
	// providersTabList lists the profile's providers with their accounts
	providersTabList = "providers"
	// providersTabAdd lists the kinds of provider the profile can add
	providersTabAdd = "add"
	// providersTabRetired lists the models the profile's settings name that their providers retired
	providersTabRetired = "retired"
	// providersTabProxy shows the sign-in proxy and the provider sign-ins it can forward with
	providersTabProxy = "proxy"
)

// providersNoModel is the value of the choice that clears a provider's default model.
const providersNoModel = "\x00none"

// providersPrimarySetting is the setting that saves every session's starting model. Saving a pick to it tells the model guards that
// the pick is used without anyone attending.
const providersPrimarySetting = "agent.model"

// providersView lists the profile's model providers with their accounts, the kinds of provider the profile can add, the models its
// settings name that their providers retired, and the sign-in proxy that shares a provider sign-in with other apps.
func providersView() View {
	return View{
		Target: "providers", Also: []string{"connect", "logins"}, Title: "Providers",
		About: "Add model providers, connect your accounts, and choose the models they offer", Group: GroupModels,
		Words:  "provider account accounts sign in login logins key api connect models usage limits timeouts retired signin-proxy proxy",
		Render: func(open Open) m.Node { return providersPage(open) },
	}
}

// providersChoice is the item each part of the view chose last, by its key, so a part shows it again when the user comes back.
type providersChoice struct {
	// list, add, retired and proxy are the items chosen in each tab, and models the model chosen in a provider's list of models
	list, add, retired, proxy, models string
	// waits is the provider list's item that the view asked for before the list has it, such as a provider it just added
	waits string
}

// providersShared is what every part of the providers view reads and changes: where it works, what it read, and how it moves between
// its parts.
type providersShared struct {
	// open is what the view got when it opened
	open Open
	// profile is the profile the view works on, where empty means the window's profile, and own says it is the profile the window works in
	profile string
	own     bool
	// page is the frame every part draws: the title, the tabs and the way back
	page kit.PageProps
	// listed are the providers, specs the kinds the profile can add, limits the overrides and retired the retired models
	listed  kit.Load[*providerv1.ListResponse]
	specs   kit.Load[*providerv1.SpecsResponse]
	limits  kit.Load[*providerv1.LimitsResponse]
	retired kit.Load[*providerv1.RetiredResponse]
	// choice is the item each part chooses when it opens, and chosen hears the item the user chose in the part tab names
	choice providersChoice
	chosen func(tab, key string)
	// show switches to the part tab names and chooses the item key there
	show func(tab, key string)
	// modeled is the provider with its model list replacing the tabs, empty while the tabs show, and models switches to a provider's
	// models, or returns to the tabs for an empty name
	modeled string
	models  func(name string)
	// rev increments whenever reload runs so child tabs refresh in place without pointer dependencies
	rev uint64
	// reload refreshes providers and dependent data in place
	reload func()
}

// providersPage draws the active providers tab and loads shared data once.
var providersPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	link := kit.UseLink(c)
	profile, words := providersAsked(open.Argument)
	tab, setTab := m.UseState(c, "")
	modeled, setModeled := m.UseState(c, "")
	choice, setChoice := m.UseUpdater(c, providersChoice{})
	mount, setMount := m.UseUpdater(c, 0)
	rev, setRev := m.UseUpdater(c, uint64(0))
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*providerv1.ListResponse, error) {
		return providerv1connect.NewProviderServiceClient(conn).List(ctx, &providerv1.ListRequest{Profile: profile})
	}, []string{"readiness"}, profile)
	specs := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*providerv1.SpecsResponse, error) {
		return providerv1connect.NewProviderServiceClient(conn).Specs(ctx, &providerv1.SpecsRequest{Profile: profile})
	}, []string{"readiness"}, profile)
	limits := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*providerv1.LimitsResponse, error) {
		return providerv1connect.NewProviderServiceClient(conn).Limits(ctx, &providerv1.LimitsRequest{Profile: profile})
	}, []string{"readiness"}, profile)
	retired := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*providerv1.RetiredResponse, error) {
		return providerv1connect.NewProviderServiceClient(conn).Retired(ctx, &providerv1.RetiredRequest{Profile: profile})
	}, []string{"readiness"}, profile)

	found := providersFind(words, listed.Value.GetProviders(), specs.Value.GetSpecs())
	current := cmp.Or(tab, found.tab)
	if choice.list == "" && found.tab == providersTabList {
		choice.list = found.key
	}
	if choice.add == "" && found.tab == providersTabAdd {
		choice.add = found.key
	}
	note := ""
	if profile != "" {
		note = w.T("Profile %s", profile)
	}
	shared := providersShared{
		open: open, profile: profile, own: profile == "" || profile == link.Reach.Profile,
		page: kit.PageProps{
			Title: w.T("Providers"), Note: note, Tab: current, Close: open.Close,
			Tabs: []kit.Tab{
				{ID: providersTabList, Title: w.T("Providers"), Count: len(listed.Value.GetProviders())},
				{ID: providersTabAdd, Title: w.As("noun", "Add")},
				{ID: providersTabRetired, Title: w.T("Retired"), Count: len(retired.Value.GetModels())},
				{ID: providersTabProxy, Title: w.T("Proxy")},
			},
			OnTab: func(id string) {
				setTab(id)
				setModeled("")
			},
		},
		listed: listed, specs: specs, limits: limits, retired: retired, choice: choice, modeled: modeled,
		chosen: func(tab, key string) {
			setChoice(func(held providersChoice) providersChoice { return providersChose(held, tab, key) })
		},
		show: func(tab, key string) {
			setTab(tab)
			setModeled("")
			setChoice(func(held providersChoice) providersChoice {
				held = providersChose(held, tab, key)
				if tab == providersTabList {
					held.waits = key
				}
				return held
			})
			setMount(func(n int) int { return n + 1 })
		},
		models: func(name string) {
			setModeled(name)
			setChoice(func(held providersChoice) providersChoice { return providersChose(held, "", "") })
		},
		rev: rev,
		reload: func() {
			listed.Reload()
			specs.Reload()
			limits.Reload()
			retired.Reload()
			setRev(func(n uint64) uint64 { return n + 1 })
		},
	}
	// A part opens once its choices were read, so the item named in the view's argument is there to choose.
	waiting := (!listed.Ready && listed.Problem == "") || (words != "" && !specs.Ready && specs.Problem == "")
	if waiting {
		return kit.Page(shared.page, kit.Empty(kit.EmptyProps{Loading: true}))
	}
	key := strconv.Itoa(mount)
	switch {
	case modeled != "":
		return providersModelList(shared).Key("models:" + modeled + key)
	case current == providersTabAdd:
		return providersKinds(shared).Key("add:" + key)
	case current == providersTabRetired:
		return providersRetired(shared).Key("retired:" + key)
	case current == providersTabProxy:
		return providersProxy(shared).Key("proxy:" + key)
	}
	return providersList(shared).Key("list:" + key)
})

// providersChose returns held with key as the item the part tab names chose. A choice in the provider list ends its wait for an item.
func providersChose(held providersChoice, tab, key string) providersChoice {
	switch tab {
	case providersTabList:
		held.list, held.waits = key, ""
	case providersTabAdd:
		held.add = key
	case providersTabRetired:
		held.retired = key
	case providersTabProxy:
		held.proxy = key
	default:
		held.models = key
	}
	return held
}

// providersAsked reads what the view was opened with: an "@profile" that names the profile to work on, then words that name a
// provider or a kind of provider to choose.
func providersAsked(argument string) (profile, words string) {
	words = strings.TrimSpace(argument)
	if first, rest, _ := strings.Cut(words, " "); strings.HasPrefix(first, "@") && len(first) > 1 {
		return strings.TrimPrefix(first, "@"), strings.TrimSpace(rest)
	}
	return "", words
}

// providersFound is the part of the view and the item in it that the words the view was opened with name.
type providersFound struct {
	// tab is the part, and key the item in it, empty when the words match nothing
	tab, key string
}

// providersFind returns the part and the item words name: a provider by its name, its title or its kind, or when no provider
// matches, a kind of provider the profile can add. Words that name nothing leave the provider list with nothing chosen.
func providersFind(words string, providers []*providerv1.Provider, specs []*providerv1.Spec) providersFound {
	needle := strings.ToLower(strings.TrimSpace(words))
	if needle == "" {
		return providersFound{tab: providersTabList}
	}
	for _, exact := range []bool{true, false} {
		for _, provider := range providers {
			names := append([]string{provider.GetName(), provider.GetDisplayName(), provider.GetSpec()}, provider.GetAliases()...)
			if providersMatch(needle, exact, names) {
				return providersFound{tab: providersTabList, key: providersProviderKey(provider.GetName())}
			}
		}
		for _, spec := range specs {
			if providersMatch(needle, exact, append([]string{spec.GetName(), spec.GetDisplayName()}, spec.GetAliases()...)) {
				return providersFound{tab: providersTabAdd, key: spec.GetName()}
			}
		}
	}
	return providersFound{tab: providersTabList}
}

// providersMatch reports whether needle matches one of names: exactly, or with each of its words in them when exact is not set.
func providersMatch(needle string, exact bool, names []string) bool {
	if exact {
		for _, name := range names {
			if strings.EqualFold(strings.TrimSpace(name), needle) {
				return true
			}
		}
		return false
	}
	joined := strings.ToLower(strings.Join(names, " "))
	for _, word := range strings.Fields(needle) {
		if !strings.Contains(joined, word) {
			return false
		}
	}
	return true
}

// providersProviderKey returns the row key for the provider named name.
func providersProviderKey(name string) string {
	return "provider\x00" + name
}

// providersAccountKey returns the row key for the account named account in the provider named name.
func providersAccountKey(name, account string) string {
	return "account\x00" + name + "\x00" + account
}

// providersKeyName returns the provider a row key names.
func providersKeyName(key string) string {
	parts := strings.Split(key, "\x00")
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

// providersCall calls the provider service over the window's connection with fn, as one call the window bounds.
func providersCall[T any](app *core.App, fn func(ctx context.Context, service providerv1connect.ProviderServiceClient) (T, error)) (T, error) {
	return core.Call(app, func(ctx context.Context, conn core.Conn) (T, error) {
		return fn(ctx, providerv1connect.NewProviderServiceClient(conn))
	})
}

// providersTell tells the user what a change did, in the server's words.
func providersTell(app *core.App, said ...string) {
	kept := make([]string, 0, len(said))
	for _, text := range said {
		if text = strings.TrimSpace(text); text != "" {
			kept = append(kept, text)
		}
	}
	if len(kept) == 0 {
		return
	}
	app.Notify(core.Note{Tone: core.ToneGood, Title: app.Words.Get().T("Providers"), Text: strings.Join(kept, " "), Key: "providers"})
}

// providersCopied puts text on the clipboard and notifies the user.
func providersCopied(app *core.App, clip m.ClipboardHandle, w *lang.Language, what, text string) {
	if strings.TrimSpace(text) == "" || clip.Copy == nil {
		return
	}
	clip.Copy(text)
	app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: w.T("Copied %s to clipboard.", what), Key: "copied"})
}

// providersTime returns ts in the local time zone, or the zero time when ts is missing, invalid, or not after the Unix epoch.
func providersTime(ts *timestamppb.Timestamp) time.Time {
	if ts == nil || !ts.IsValid() || ts.GetSeconds() <= 0 {
		return time.Time{}
	}
	return kit.At(ts)
}

// providersAt says when at is, in the window's language: its time of day when it is today, its date and time otherwise, and nothing
// when at is zero.
func providersAt(w *lang.Language, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	local, now := at.Local(), time.Now()
	if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
		return w.Clock(local)
	}
	return w.When(local)
}

// providersSeconds says a length of time given in seconds, and nothing when seconds is zero or less.
func providersSeconds(seconds float64) string {
	if seconds <= 0 {
		return ""
	}
	return kit.Took(time.Duration(seconds * float64(time.Second)))
}

// providersNumber writes seconds as a decimal number for a form field, and nothing when seconds is zero or less.
func providersNumber(seconds float64) string {
	if seconds <= 0 {
		return ""
	}
	return strconv.FormatFloat(seconds, 'f', -1, 64)
}

// providersOrigin says where a credential comes from, with the variable, program or file it comes from, and nothing when there is
// none.
func providersOrigin(w *lang.Language, origin providerv1.Origin, source string) string {
	said := ""
	switch origin {
	case providerv1.Origin_ORIGIN_SAVED:
		said = w.T("Saved in the profile")
	case providerv1.Origin_ORIGIN_ENVIRONMENT:
		said = w.T("An environment variable")
	case providerv1.Origin_ORIGIN_EXTERNAL:
		said = w.T("Another program on this host")
	case providerv1.Origin_ORIGIN_UNNEEDED:
		return w.T("Not needed")
	}
	source = kit.OneLine(source)
	switch {
	case said == "":
		return source
	case source == "":
		return said
	}
	return w.T("%s (%s)", said, source)
}

// providersYAML writes text as the YAML string a connection's account field takes.
func providersYAML(text string) string {
	encoded, err := json.Marshal(text)
	if err != nil {
		return text
	}
	return string(encoded)
}

// providersHas reports whether message holds a value in its field named name, which tells an optional field the server left out from
// one it sent.
func providersHas(message proto.Message, name string) bool {
	if message == nil {
		return false
	}
	reflected := message.ProtoReflect()
	if !reflected.IsValid() {
		return false
	}
	field := reflected.Descriptor().Fields().ByName(protoreflect.Name(name))
	return field != nil && reflected.Has(field)
}

// providersNodes returns the nodes that are there, so a part that has nothing to show is left out.
func providersNodes(nodes ...m.Node) []m.Node {
	kept := make([]m.Node, 0, len(nodes))
	for _, node := range nodes {
		if node != nil {
			kept = append(kept, node)
		}
	}
	return kept
}

// providersColumn stacks detail sections vertically, omitting nil entries.
func providersColumn(nodes ...m.Node) m.Node {
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, providersNodes(nodes...)...)
}
