package secrets

import (
	"context"
	"slices"
	"strings"

	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// vaultPlace is the user's place in the vault view.
type vaultPlace struct {
	Profile string
	Page    string // vaultTabs, or one of the other pages
	Tab     string // Tab to show first
	Handle  string // Item to show
	Add     string // Details after "add": the kind, the name, the site and fields as field=value
	Search  string // A password manager, or search text that filters the items
}

// Pages and tabs in the view.
const (
	vaultTabs = ""
	vaultItem = "item"
	vaultAdd  = "add"

	tabItems    = "items"
	tabManagers = "managers"
	tabKey      = "key"
)

// parseVault reads the argument for /vault: a verb and its arguments, a password manager, or search text.
func parseVault(arg string) vaultPlace {
	profile, rest := profiled(arg)
	at := vaultPlace{Profile: profile, Tab: tabItems}
	verb, after, _ := strings.Cut(rest, " ")
	after = strings.TrimSpace(after)
	switch strings.ToLower(verb) {
	case "", "list":
	case "item", "change", "remove":
		if words := split(after); len(words) > 0 {
			at.Page, at.Handle = vaultItem, words[0]
		}
	case "add":
		at.Page, at.Add = vaultAdd, after
	case "managers", "on", "off", "lock", "unlock":
		at.Tab = tabManagers
	case "key":
		at.Tab = tabKey
	default:
		at.Search = rest
	}
	return at
}

// vaultRoot is the vault view. It shows the tabs, or the item page requested in its argument.
var vaultRoot = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at, goTo := state.UseState(c, parseVault(arg))
	d := desk{env: env, profile: at.Profile}
	// The profile's own items load right away. A password manager can take longer to list its items.
	own := kit.UseQuery(c, func(ctx context.Context) (*vaultv1.ListResponse, error) {
		return d.vault().List(ctx, &vaultv1.ListRequest{Profile: d.profile, Bare: true})
	}, d.profile)
	listed := kit.UseQuery(c, func(ctx context.Context) (*vaultv1.ListResponse, error) {
		return d.vault().List(ctx, &vaultv1.ListRequest{Profile: d.profile})
	}, d.profile)
	d.changed = listed.Reload

	home := func() { goTo(vaultPlace{Profile: at.Profile, Tab: tabItems}) }
	show := listed
	if at.Page == vaultTabs && !listed.Loaded && listed.Err == nil && own.Loaded {
		show = own
	}
	return kit.Body(kit.BodyProps{},
		d.about(),
		kit.Load(show, func(r *vaultv1.ListResponse) element.Node {
			switch at.Page {
			case vaultItem:
				return itemPage(itemProps{desk: d, handle: at.Handle, fields: r.GetItemFields(), leave: home}).Key("item")
			case vaultAdd:
				return addPage(addProps{desk: d, kinds: r.GetKinds(), fields: r.GetItemFields(), start: at.Add, leave: home,
					added: func(i *vaultv1.Item) { goTo(vaultPlace{Profile: at.Profile, Page: vaultItem, Handle: i.GetHandle()}) },
				}).Key("add")
			}
			return vaultPage(vaultProps{desk: d, listed: r, whole: listed.Loaded, waiting: listed.Pending, tab: at.Tab, search: at.Search}).Key("tabs")
		}),
	)
})

// vaultProps are the props of vaultPage.
type vaultProps struct {
	desk
	listed  *vaultv1.ListResponse
	whole   bool // The answer includes the password managers' items
	waiting bool // Another answer is on its way
	tab     string
	search  string
}

// vaultPage shows the vault's tabs: the items, the password managers and the vault key.
var vaultPage = component.New(func(c *state.Ctx, props vaultProps) element.Node {
	d, r := props.desk, props.listed
	search, setSearch := state.UseState(c, props.search)
	tab, manager := props.tab, ""
	if s := namedManager(r.GetSources(), props.search); s != nil {
		// The search matches a password manager, so its tab opens instead of the filtered items.
		tab, manager = tabManagers, s.GetName()
		if search == props.search {
			search = ""
		}
	}
	running := slices.ContainsFunc(r.GetSources(), func(s *vaultv1.Source) bool { return unlocked(s) })
	var waiting element.Node
	if props.waiting {
		waiting = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Checking the password managers")}})
	}
	return column(
		kit.Quiet(kit.T("The agent fills these into web pages by name. It never sees your passwords or card numbers.")),
		toolbar([]kit.Action{
			{Label: kit.T("Add an item"), Key: "a", Primary: true, Disabled: !props.whole, Do: func() {
				d.push(kit.T("Add an item"), addPage(addProps{
					desk: d, kinds: r.GetKinds(), fields: r.GetItemFields(), leave: func() { d.env.Back() },
					added: func(i *vaultv1.Item) {
						d.env.Back()
						d.openItem(i, r.GetItemFields())
					},
				}))
			}},
			{Label: kit.T("Lock all password managers"), Key: "z", Hidden: !running, Do: func() { d.env.Run(d.lock("", kit.T("Password managers"))) }},
			{Label: kit.T("Reload"), Key: "r", Disabled: props.waiting, Do: d.changed},
			{Label: kit.T("Show all items"), Key: "x", Hidden: search == "", Do: func() { setSearch("") }},
		}),
		kit.Tabs(tab,
			kit.Tab{ID: tabItems, Label: kit.T("Items"), Content: itemsTab(itemsProps{vaultProps: props, search: search})},
			kit.Tab{ID: tabManagers, Label: kit.T("Password managers"), Content: managersTab(managersProps{vaultProps: props, start: manager})},
			kit.Tab{ID: tabKey, Label: kit.T("Vault key"), Content: keyTab(props)},
		),
		waiting,
	)
})

// itemsProps are the props of itemsTab.
type itemsProps struct {
	vaultProps
	search string
}

// itemsTab is the table of items, without their secrets.
var itemsTab = component.New(func(c *state.Ctx, props itemsProps) element.Node {
	d, r := props.desk, props.listed
	all := r.GetItems()
	kind := func(i *vaultv1.Item) string { return kindTitle(r.GetKinds(), i.GetKind()) }
	if props.search != "" {
		all = slices.DeleteFunc(slices.Clone(all), func(i *vaultv1.Item) bool {
			return !matches(props.search, i.GetHandle(), i.GetLabel(), i.GetIdentifier(), i.GetOrigin(), i.GetSource(), kind(i))
		})
	}
	selected := useRow(c, all, (*vaultv1.Item).GetHandle)
	var locked []string
	for _, name := range r.GetLocked() {
		locked = append(locked, kit.T("%s is locked, so its accounts are hidden. Unlock it under \"Password managers\".", name))
	}
	var narrowed element.Node
	empty := kit.T("The vault is empty. Use \"Add an item\" to add an account, a card or an address.")
	if props.search != "" {
		narrowed = kit.Quiet(kit.T("Showing only items that match \"%s\".", props.search))
		empty = kit.T("No items match.")
	}
	return column(
		banners(style.Warning, locked...), narrowed,
		component.Responsive(component.Props{Key: "items", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*vaultv1.Item]{
				{Title: kit.T("Name"), Width: style.Fr(3), Text: (*vaultv1.Item).GetLabel},
				{Title: kit.T("Kind"), Width: 9, Text: kind},
				{Title: kit.T("Signs in as"), Width: style.Fr(3), Text: func(i *vaultv1.Item) string { return kit.Or(i.GetIdentifier(), "-") }},
				{Title: kit.T("Site"), Width: style.Fr(3), Text: (*vaultv1.Item).GetOrigin},
			}
			if size.W >= 90 {
				columns = append(columns, kit.Column[*vaultv1.Item]{Title: kit.T("Stored in"), Width: style.Fr(2), Quiet: true, Text: (*vaultv1.Item).GetSource})
			}
			return lead(kit.Table(kit.TableProps[*vaultv1.Item]{
				Label: kit.T("Items"), Items: all, Key: (*vaultv1.Item).GetHandle, Selected: selected, Filter: len(all) > 8, Empty: empty,
				Columns: columns, OnOpen: func(i *vaultv1.Item) { d.openItem(i, r.GetItemFields()) },
				Actions: func(i *vaultv1.Item) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Open"), Key: "e", Do: func() { d.openItem(i, r.GetItemFields()) }},
						d.removeItem(i, nil),
					}
				},
			}))
		}),
	)
})

// kindTitle returns the title for a kind of item.
func kindTitle(kinds []*vaultv1.Kind, kind string) string {
	for _, k := range kinds {
		if k.GetKind() == kind {
			return k.GetTitle()
		}
	}
	switch kind {
	case "login":
		return kit.T("Account")
	case "payment":
		return kit.T("Card")
	case "address":
		return kit.T("Address")
	}
	return kit.Humanize(kind)
}
