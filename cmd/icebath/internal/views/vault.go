package views

import (
	"cmp"
	"context"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	vaultv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/vault/v1/vaultv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// vaultSection is the settings section of the vault.
const vaultSection = "vault"

// The vault view's tabs.
const (
	vaultTabItems    = "items"
	vaultTabManagers = "managers"
	vaultTabKey      = "key"
)

// vaultView is the autofill vault view: the accounts, cards and addresses the agent fills in on websites, the password managers
// it reads, and where the vault key is.
func vaultView() View {
	return View{
		Target: "vault", Title: "Vault", About: "Accounts, cards and addresses the agent fills in on websites without seeing a password",
		Group: GroupSafety, Words: "autofill passwords logins accounts cards addresses password manager keychain unlock",
		Render: func(open Open) m.Node { return vaultPage(open) },
	}
}

// vaultNarrow splits what the vault view is opened with into the profile an "@profile" word gives and the words after it.
func vaultNarrow(argument string) (profile, rest string) {
	argument = strings.TrimSpace(argument)
	if !strings.HasPrefix(argument, "@") {
		return "", argument
	}
	word, rest, _ := strings.Cut(argument, " ")
	return strings.TrimPrefix(word, "@"), strings.TrimSpace(rest)
}

// vaultOpening is what the vault view opens on.
type vaultOpening struct {
	// profile is the profile with the vault to show, empty to show the window profile
	profile string
	// tab is the tab that shows first
	tab string
	// choose is the item or the password manager to choose
	choose string
	// add starts adding an item as the view opens
	add bool
}

// vaultOpen reads what the vault view is opened with: an "@profile", then list, item or remove with a handle, managers, on, off or
// lock with a password manager, key, add, or the handle or password manager to choose.
func vaultOpen(argument string) vaultOpening {
	profile, rest := vaultNarrow(argument)
	word, after, _ := strings.Cut(rest, " ")
	first, _, _ := strings.Cut(strings.TrimSpace(after), " ")
	opening := vaultOpening{profile: profile, tab: vaultTabItems}
	switch strings.ToLower(word) {
	case "", "list":
	case "item", "change", "remove":
		opening.choose = first
	case "managers", "unlock":
		opening.tab = vaultTabManagers
	case "on", "off", "lock":
		opening.tab, opening.choose = vaultTabManagers, first
	case "key":
		opening.tab = vaultTabKey
	case "add":
		opening.add = true
	default:
		opening.choose = rest
	}
	return opening
}

// vaultPage draws the vault items, the password managers and the vault key, and adds, changes and removes items, turns password
// managers on and off, unlocks and locks them, and moves the key.
var vaultPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	opening := vaultOpen(open.Argument)
	profile := opening.profile
	tab, setTab := m.UseState(c, opening.tab)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*vaultv1.ListResponse, error) {
		return vaultv1connect.NewVaultServiceClient(conn).List(ctx, &vaultv1.ListRequest{Profile: profile})
	}, nil, profile)

	sources := map[string]*vaultv1.Source{}
	for _, source := range listed.Value.GetSources() {
		sources[source.GetName()] = source
	}
	kinds := map[string]*vaultv1.Kind{}
	for _, kind := range listed.Value.GetKinds() {
		kinds[kind.GetKind()] = kind
	}
	chosen := opening.choose
	add := func() {
		vaultAdd(nav, app, w, profile, listed.Value, listed.Reload)
	}
	settled := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if !listed.Ready || settled.Current {
			return nil
		}
		settled.Current = true
		if opening.add {
			add()
		}
		if opening.tab == vaultTabItems && sources[opening.choose] != nil {
			setTab(vaultTabManagers)
		}
		return nil
	}, listed.Ready)

	told := func(note string) {
		if note != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Vault"), Text: note, Key: "vault"})
		}
		listed.Reload()
	}
	key := listed.Value.GetKey()
	moves := vaultMoves(w, nav, app, profile, key, told)
	unlocked := 0
	for _, source := range listed.Value.GetSources() {
		if source.GetState() == "on" && !source.GetLocked() && !source.GetReady() {
			unlocked++
		}
	}
	actions := []kit.Action{
		{Key: "n", Title: w.T("add"), Run: add, Off: off(len(listed.Value.GetKinds()) == 0, w.T("There are no kinds of item to add."))},
	}
	if tab == vaultTabManagers {
		actions = append(actions, kit.Action{Key: "L", Title: w.T("lock all"), Off: off(unlocked == 0, w.T("No password manager is unlocked.")),
			Run: func() {
				run.Do(w.T("Vault"), func(ctx context.Context, conn core.Conn) error {
					answer, err := vaultv1connect.NewVaultServiceClient(conn).Lock(ctx, &vaultv1.LockRequest{Profile: profile})
					if err == nil {
						told(answer.GetNote())
					}
					return err
				})
			}})
	}
	if tab == vaultTabKey {
		actions = append(actions, kit.Action{Key: "m", Title: w.T("move key"), Main: true,
			Off: off(len(moves) == 0, w.T("The key has no other place to move to right now.")),
			Run: func() {
				if len(moves) == 1 {
					moves[0].Run()
					return
				}
				options := make([]kit.Option, 0, len(key.GetMoves()))
				for _, to := range key.GetMoves() {
					options = append(options, kit.Option{Value: to, Title: w.Capital(vaultPlace(w, to))})
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Pick(kit.PickProps{Title: w.T("Move the vault key"), Options: options, Current: key.GetStorage(), Close: close,
						Submit: func(_ context.Context, to string) error {
							for n, each := range key.GetMoves() {
								if each == to {
									moves[n].Run()
								}
							}
							return nil
						}})
				})
			}})
	}
	actions = append(actions,
		kit.Action{Key: "R", Title: w.T("refresh"), Run: listed.Reload},
		kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(vaultSection) }},
	)
	var notes []string
	if items := len(listed.Value.GetItems()); items > 0 {
		notes = append(notes, w.N(items, "%d item", "%d items", items))
	}
	if locked := len(listed.Value.GetLocked()); locked > 0 {
		notes = append(notes, w.N(locked, "%d password manager locked", "%d password managers locked", locked))
	}
	note := strings.Join(notes, ", ")
	if profile != "" {
		note = strings.TrimSpace("@" + profile + "  " + note)
	}
	page := kit.PageProps{
		Title: w.T("Vault"), Note: note, Actions: actions, Close: open.Close, Busy: run.Busy || (listed.Loading && listed.Ready), Tab: tab,
		OnTab: setTab,
		Tabs: []kit.Tab{
			{ID: vaultTabItems, Title: w.T("Items"), Count: len(listed.Value.GetItems())},
			{ID: vaultTabManagers, Title: w.T("Password managers"), Count: len(listed.Value.GetSources())},
			{ID: vaultTabKey, Title: w.As("credential", "Key")},
		},
	}
	if !listed.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: listed.Problem == "", Problem: listed.Problem}))
	}

	switch tab {
	case vaultTabManagers:
		return m.Fragment(kit.Browse(kit.BrowseProps[*vaultv1.Source]{
			Page: page, ID: "vault-managers", Items: listed.Value.GetSources(), Choose: chosen,
			Empty: kit.EmptyProps{Title: w.T("No password managers"),
				About: w.T("No password manager is available to the vault.")},
			Row: func(source *vaultv1.Source) kit.Row {
				state, tone := vaultManagerState(w, source)
				row := kit.Row{Key: source.GetName(), Title: kit.OneLine(cmp.Or(source.GetDisplayName(), source.GetName())), Note: state, Tone: tone,
					Find: source.GetName()}
				if source.GetState() != "on" {
					row.Dim = true
				}
				return row
			},
			Detail: func(source *vaultv1.Source) m.Node {
				state, tone := vaultManagerState(w, source)
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.OneLine(cmp.Or(source.GetDisplayName(), source.GetName())), cmp.Or(source.GetNeeds(), source.GetMissing())),
					kit.Facts([]kit.Fact{
						{Name: w.T("Name"), Value: source.GetName(), Code: true},
						{Name: w.T("State"), Value: state, Tone: tone},
					}),
					kit.Quiet(th, w.T("While a password manager is in use, the agent signs in to sites with its accounts. "+
						"A locked password manager needs its master password first, which icebath keeps in memory only.")),
				)
			},
			Actions: func(source *vaultv1.Source) []kit.Action {
				name := source.GetName()
				title := cmp.Or(source.GetDisplayName(), name)
				on := source.GetState() == "on"
				switchTitle := w.T("turn on")
				if on {
					switchTitle = w.T("turn off")
				}
				missing := off(source.GetState() == "missing", cmp.Or(source.GetMissing(), w.T("Its program is not installed.")))
				if source.GetState() == vaultNeedsSetting {
					missing = source.GetNeeds()
				}
				flip := kit.Action{Key: "space", Title: switchTitle, Off: missing, Run: func() {
					run.Do(w.T("Vault"), func(ctx context.Context, conn core.Conn) error {
						answer, err := vaultv1connect.NewVaultServiceClient(conn).SetSource(ctx, &vaultv1.SetSourceRequest{Profile: profile,
							Name: name, On: !on})
						if err == nil {
							told(answer.GetNote())
						}
						return err
					})
				}}
				// Enter unlocks or locks a password manager in use, and turns it on or off when there is nothing to unlock or lock. Unlocking
				// signs in, so it has the sign-in key too, and locking signs out.
				var acts []kit.Action
				switch {
				case source.GetState() == vaultNeedsSetting:
					// A password manager that waits for a setting opens that setting, which its sentence names.
					if key := vaultSettingIn(source.GetNeeds()); key != "" {
						acts = append(acts, kit.Action{Key: "enter", Also: []string{"e"}, Title: w.T("open setting"), Main: true,
							Run: func() { nav.Setting(key) }})
					}
				case on && source.GetLocked():
					acts = append(acts, kit.Action{Key: "enter", Also: []string{"a"}, Title: w.T("unlock"), Main: true, Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Prompt(kit.PromptProps{Title: w.T("Unlock %s", title), Action: w.T("Unlock"), Secret: true, Close: close,
								About: w.T("Type the master password. icebath keeps it in memory only, until it stops or the unlock times out."),
								Submit: func(ctx context.Context, password string) error {
									answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*vaultv1.UnlockResponse, error) {
										return vaultv1connect.NewVaultServiceClient(conn).Unlock(ctx, &vaultv1.UnlockRequest{Profile: profile, Name: name,
											MasterPassword: password})
									})
									if err == nil {
										told(answer.GetNote())
									}
									return err
								}})
						})
					}})
				case on && !source.GetReady():
					acts = append(acts, kit.Action{Key: "enter", Also: []string{"d"}, Title: w.T("lock"), Main: true, Run: func() {
						run.Do(w.T("Vault"), func(ctx context.Context, conn core.Conn) error {
							answer, err := vaultv1connect.NewVaultServiceClient(conn).Lock(ctx, &vaultv1.LockRequest{Profile: profile, Name: name})
							if err == nil {
								told(answer.GetNote())
							}
							return err
						})
					}})
				default:
					// The heading says why a password manager is not available, so its switch is not the main action, which would say it again.
					flip.Key, flip.Also, flip.Main = "enter", []string{"space"}, missing == ""
					return []kit.Action{flip}
				}
				return append(acts, flip)
			},
		})).Key(vaultTabManagers)
	case vaultTabKey:
		return m.Fragment(kit.Page(page, vaultKeyReport(w, th, key, moves))).Key(vaultTabKey)
	}

	return m.Fragment(kit.Browse(kit.BrowseProps[*vaultv1.Item]{
		Page: page, ID: "vault-items", Items: listed.Value.GetItems(), Choose: chosen,
		Empty: kit.EmptyProps{Title: w.T("The vault has no items yet"),
			About:  w.T("Save an account, a card or an address, and the agent fills it in on websites without seeing a password or a card number."),
			Action: &kit.Action{Title: w.T("Add an item"), Run: add}},
		Row: func(item *vaultv1.Item) kit.Row {
			row := kit.Row{Key: item.GetHandle(), Title: kit.OneLine(cmp.Or(item.GetLabel(), item.GetHandle())),
				Note: kit.OneLine(cmp.Or(item.GetIdentifier(), item.GetOrigin())), Plain: true,
				Group: cmp.Or(kinds[item.GetKind()].GetTitle(), item.GetKind()), Find: item.GetHandle() + " " + item.GetOrigin()}
			if !item.GetLocal() {
				row.Badge = cmp.Or(sources[item.GetSource()].GetDisplayName(), item.GetSource())
			}
			return row
		},
		Detail: func(item *vaultv1.Item) m.Node {
			return vaultItem(vaultItemProps{profile: profile, item: item, kind: kinds[item.GetKind()],
				source: cmp.Or(sources[item.GetSource()].GetDisplayName(), item.GetSource())})
		},
		Actions: func(item *vaultv1.Item) []kit.Action {
			handle := item.GetHandle()
			title := kit.OneLine(cmp.Or(item.GetLabel(), handle))
			elsewhere := off(!item.GetLocal(), w.T("This item lives in %s, so change it there.",
				cmp.Or(sources[item.GetSource()].GetDisplayName(), item.GetSource())))
			change := func() {
				nav.Ask(func(close func()) m.Node {
					return vaultChange(vaultChangeProps{profile: profile, handle: handle, title: title, fields: listed.Value.GetItemFields(),
						done: told, close: close})
				})
			}
			return []kit.Action{
				{Key: "enter", Also: []string{"e"}, Title: w.T("change"), Main: true, Off: elsewhere, Run: change},
				{Key: "o", Title: w.T("open site"), Off: off(item.GetOrigin() == "", w.T("This item has no site.")),
					Run: func() { nav.Link(item.GetOrigin()) }},
				{Key: "c", Title: w.T("copy handle"), Run: func() { clip.Copy(handle) }},
				{Key: "d", Title: w.T("remove"), Danger: true, Off: elsewhere, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", title), Detail: item.GetOrigin(), Danger: true,
							Action: w.T("Remove"), Close: close,
							About: w.T("The item and everything saved with it, including its password or card number, are permanently removed from the vault."),
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*vaultv1.RemoveResponse, error) {
									return vaultv1connect.NewVaultServiceClient(conn).Remove(ctx, &vaultv1.RemoveRequest{Profile: profile, Handle: handle,
										RequestId: uuid.NewString()})
								})
								if err == nil {
									told(answer.GetNote())
								}
								return err
							}})
					})
				}},
			}
		},
	})).Key(vaultTabItems)
})

// vaultManagerState says in a few words whether a password manager is in use, locked or available, and its tone.
func vaultManagerState(w *lang.Language, source *vaultv1.Source) (string, core.Tone) {
	switch source.GetState() {
	case "on":
		switch {
		case source.GetLocked():
			return w.T("In use, locked"), core.ToneWarn
		case source.GetReady():
			return w.T("In use, works without unlocking"), core.ToneGood
		}
		return w.T("In use, unlocked"), core.ToneGood
	case "off":
		return w.T("Off"), core.ToneInfo
	case vaultNeedsSetting:
		return w.T("Needs a setting"), core.ToneWarn
	case "missing":
		return w.T("Not installed"), core.ToneError
	}
	return source.GetState(), core.ToneInfo
}

// vaultNeedsSetting is the state of a password manager that is installed and waits for a setting to change before it can be used.
const vaultNeedsSetting = "needs_setting"

// vaultSettingIn extracts a setting key such as browser.use_real_profile from a sentence, returning empty when none appears.
func vaultSettingIn(text string) string {
	for _, word := range strings.Fields(text) {
		word = strings.Trim(word, ".,;:()'\"")
		named := strings.Contains(word, ".") && strings.IndexFunc(word, func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '.'
		}) < 0
		if named {
			return word
		}
	}
	return ""
}

// vaultItemProps configure the detail pane for one vault item.
type vaultItemProps struct {
	// profile is the profile with the vault, empty to use the window profile
	profile string
	// item is the vault's listing of the item
	item *vaultv1.Item
	// kind is the kind of item, with its fields
	kind *vaultv1.Kind
	// source is the name of the vault or password manager the item is in, for people
	source string
}

// vaultItem draws one vault item: what it is, where it is filled, and each of its fields, a secret field only as saved or not.
var vaultItem = m.Component(func(c *m.Ctx, p vaultItemProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	handle := p.item.GetHandle()
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*vaultv1.ItemResponse, error) {
		return vaultv1connect.NewVaultServiceClient(conn).Item(ctx, &vaultv1.ItemRequest{Profile: p.profile, Handle: handle})
	}, nil, p.profile, handle)
	where := w.T("This profile's vault")
	if !p.item.GetLocal() {
		where = p.source
	}
	codes := ""
	if p.item.GetOtp() {
		codes = w.T("Filled with the password")
	}
	var fields []kit.Fact
	for _, value := range read.Value.GetValues() {
		field := value.GetField()
		// The name, the site and the account an item signs in as show above the fields already.
		if key := field.GetKey(); key == vaultLabel || key == vaultOrigin || key == vaultIdentifier && p.item.GetIdentifier() != "" {
			continue
		}
		fields = append(fields, kit.Fact{Name: cmp.Or(field.GetTitle(), field.GetKey()), Value: vaultShown(w, value)})
	}
	about := []kit.Fact{
		{Name: w.T("Kind"), Value: cmp.Or(p.kind.GetTitle(), p.item.GetKind())},
		{Name: w.T("Site"), Value: p.item.GetOrigin(), Code: true},
		{Name: w.T("Signs in as"), Value: p.item.GetIdentifier()},
		{Name: w.T("One-time codes"), Value: codes},
		{Name: w.T("Kept in"), Value: where},
		{Name: w.T("Handle"), Value: handle, Code: true},
	}
	// The item's facts and its fields share one name column.
	width := kit.FactsWidth(about, fields)
	var part m.Node
	switch {
	case !p.item.GetLocal():
		part = kit.Quiet(th, w.T("%s keeps this item, so its fields are read there when the agent fills them.", p.source))
	case read.Problem != "":
		part = m.Text(read.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case !read.Ready:
		part = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
	case len(fields) > 0:
		part = kit.Part(th, w.T("Fields"), kit.FactsWide(fields, width))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.OneLine(cmp.Or(p.item.GetLabel(), handle)), p.kind.GetAbout()),
		kit.FactsWide(about, width),
		part,
	)
})

// vaultShown writes the value of one field as the vault lets a client show it: the value of a field that is not secret, with the title
// of a choice, and for a secret field only whether it is saved.
func vaultShown(w *lang.Language, value *vaultv1.Value) string {
	field := value.GetField()
	switch {
	case field.GetSecret() && value.GetSet():
		return w.T("Saved, never shown")
	case field.GetSecret():
		return w.T("Not saved")
	case !value.GetSet():
		return ""
	}
	for _, choice := range field.GetChoices() {
		if choice.GetValue() == value.GetValue() && choice.GetTitle() != "" {
			return choice.GetTitle()
		}
	}
	return value.GetValue()
}

// vaultMoves returns, for each place the vault key can move to, a move that asks first.
func vaultMoves(w *lang.Language, nav kit.Nav, app *core.App, profile string, key *vaultv1.Key, told func(string)) []kit.Action {
	moves := make([]kit.Action, 0, len(key.GetMoves()))
	for _, to := range key.GetMoves() {
		title := w.T("Move it to %s", vaultPlace(w, to))
		moves = append(moves, kit.Action{Title: title, Main: len(moves) == 0, Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Move the vault key to %s?", vaultPlace(w, to)), Action: w.T("Move"), Close: close,
					About: w.T("icebath copies the key to the new place and deletes the old copy only once the new one opens the vault."),
					Run: func(ctx context.Context) error {
						answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*vaultv1.MoveKeyResponse, error) {
							return vaultv1connect.NewVaultServiceClient(conn).MoveKey(ctx, &vaultv1.MoveKeyRequest{Profile: profile, To: to})
						})
						if err == nil {
							told(answer.GetNote())
						}
						return err
					}})
			})
		}})
	}
	return moves
}

// vaultKeyReport draws where the vault key is, where a new key is made, and the moves to the places it can go to.
func vaultKeyReport(w *lang.Language, th m.Theme, key *vaultv1.Key, moves []kit.Action) m.Node {
	about := w.T("The key encrypts every item in this profile's vault.")
	if key.GetStorage() == "none" {
		about = w.T("The first item you save makes the key, in the place below.")
	}
	// Where a new key goes is news only when it is not where the key is now.
	next := ""
	if key.GetConfigured() != key.GetStorage() {
		next = w.Capital(vaultPlace(w, key.GetConfigured()))
	}
	return kit.Scroll("vault-key",
		kit.Heading(th, kit.OneLine(w.Capital(vaultPlace(w, key.GetStorage()))), about),
		kit.Facts([]kit.Fact{
			{Name: w.T("Key file"), Value: kit.Tilde(key.GetPath()), Code: true},
			{Name: w.T("Keychain service"), Value: key.GetService(), Code: true},
			{Name: w.T("Keychain account"), Value: key.GetAccount(), Code: true},
			{Name: w.T("New keys go to"), Value: next},
			{Name: w.T("Keychain"), Value: key.GetKeychain()},
			{Name: w.T("Copy left behind"), Value: key.GetKeychainLeft(), Tone: core.ToneWarn},
		}),
		kit.Quiet(th, vaultLeft(w, key)),
		kit.Buttons("vault-key-act", moves...),
	)
}

// vaultLeft explains a copy of the key a move to a file could not delete from the keychain, and says nothing when none is left.
func vaultLeft(w *lang.Language, key *vaultv1.Key) string {
	if key.GetKeychainLeft() == "" {
		return ""
	}
	return w.T("A copy of the key is still in the keychain under the account %s. Delete it there once you no longer need it.",
		key.GetKeychainLeft())
}

// vaultPlace says where the vault key is kept, in the window's language.
func vaultPlace(w *lang.Language, place string) string {
	switch place {
	case "file":
		return w.T("a file beside the vault")
	case "keychain":
		return w.T("the system keychain")
	case "none":
		return w.T("Not made yet")
	}
	return place
}
