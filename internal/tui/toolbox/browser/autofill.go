package browser

import (
	"context"
	"crypto/rand"
	"slices"

	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1/vaultv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// kept is a line of the Autofill tab: an item, a password manager or the key of the vault.
type kept struct {
	key, group string
	item       *vaultv1.Item
	source     *vaultv1.Source
}

// The states of a password manager (vault.v1.Source.state).
const (
	inUse   = "on"
	off     = "off"
	waits   = "needs_setting"
	missing = "missing"
)

// unlocking is a password manager to unlock, with its master password on the way.
type unlocking struct {
	name string
	word *kit.Secret
}

type turning struct {
	name string
	on   bool
}

type removing struct{ handle, label, site string }

// autofill lists what the agent fills into web pages: what the profile's own vault and the password managers hold, without any secret.
var autofill = component.View(func(c *state.Ctx) element.Node {
	tell := kit.UseTell(c)
	open, unlock := state.UseState[*vaultv1.Source](c, nil)
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*vaultv1.ListResponse, error) {
		return vaultv1connect.NewVaultServiceClient(conn).List(ctx, &vaultv1.ListRequest{})
	})
	remove := link.Do(c, link.Act[removing]{Name: "Remove the item",
		Ask: func(r removing) *link.Question {
			return &link.Question{Title: "Remove " + r.label + "?", Text: "The agent can no longer fill it in on " + r.site + ", and the server deletes what it holds. It cannot be brought back.", Yes: "Remove it", Danger: true}
		},
		Done: func(removing, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, r removing) (link.Outcome, error) {
			done, err := vaultv1connect.NewVaultServiceClient(conn).Remove(ctx, &vaultv1.RemoveRequest{Handle: r.handle, RequestId: rand.Text()})
			return link.Judge(done.GetRemoved(), kit.Plain(done.GetNote()), ""), err
		}})
	turn := link.Do(c, link.Act[turning]{Name: "Password manager",
		Done: func(turning, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, t turning) (link.Outcome, error) {
			done, err := vaultv1connect.NewVaultServiceClient(conn).SetSource(ctx, &vaultv1.SetSourceRequest{Name: t.name, On: t.on})
			return link.Did(done.GetNote()), err
		}})
	lock := link.Do(c, link.Act[string]{Name: "Lock",
		Done: func(string, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			done, err := vaultv1connect.NewVaultServiceClient(conn).Lock(ctx, &vaultv1.LockRequest{Name: name})
			return link.Did(done.GetNote()), err
		}})
	opened := link.Do(c, link.Act[unlocking]{Name: "Unlock",
		Done: func(_ unlocking, out link.Outcome) { listed.Reload(); tell("Unlocked", out) },
		Call: func(ctx context.Context, conn link.Conn, u unlocking) (link.Outcome, error) {
			done, err := vaultv1connect.NewVaultServiceClient(conn).Unlock(ctx, &vaultv1.UnlockRequest{Name: u.name, MasterPassword: u.word.Take()})
			return link.Did(done.GetNote()), err
		}})
	edit := ui.UseInBrowser(c, "Add and edit items", "w", "browser", vault)

	var form element.Node
	if open != nil {
		form = kit.Ask(kit.AskProps[string]{Title: "Unlock " + open.GetDisplayName(), Yes: "Unlock", Forget: true, Shut: func() { unlock(nil) },
			About: "The server keeps the unlock in memory only, until icebath stops or it times out. The agent then signs in with the accounts in " + open.GetDisplayName() + ".",
			Fields: func(value state.Binding[string]) element.Node {
				return kit.Entry{Label: "Master password", First: true, Needed: true, Secret: true}.In(value)
			},
			Send: func(ctx context.Context, word string) error {
				return opened.Submit(ctx, unlocking{open.GetName(), kit.Hide(word)})
			}})
	}

	return element.Fragment(form, ui.Show(listed, func(all *vaultv1.ListResponse) element.Node {
		page := []ui.Command{edit}
		if n := len(slices.DeleteFunc(slices.Clone(all.GetSources()), func(s *vaultv1.Source) bool { return !lockable(s) })); n > 1 {
			page = append(page, ui.Do("Lock every password manager", "shift+l", lock, ""))
		}
		var none element.Node
		if !slices.ContainsFunc(all.GetItems(), (*vaultv1.Item).GetLocal) {
			none = ui.Quiet("Nothing is saved in this profile's own vault.", ui.Line)
		}
		return ui.Page([]element.Node{ui.Buttons(false, page...), none}, ui.Browse(ui.Browser[kept]{Label: "Autofill", Items: keeping(all), Page: page,
			Key: func(k kept) string { return k.key }, Group: func(k kept) string { return k.group },
			Text: func(k kept) string { return k.item.GetHandle() + " " + k.item.GetSource() },
			Row: func(k kept) ui.Row {
				switch {
				case k.item != nil:
					about := k.item.GetOrigin()
					if k.item.GetIdentifier() != "" {
						about = k.item.GetIdentifier() + " on " + about
					}
					return ui.Row{Name: kit.Plain(k.item.GetLabel()), About: kit.Plain(about), Status: kit.Plain(k.item.GetSource())}
				case k.source != nil:
					return sourced(k.source)
				}
				return ui.Row{Name: "Vault key", Status: map[string]string{"file": "In a file", "keychain": "In the keychain", "none": "Not made yet"}[all.GetKey().GetStorage()]}
			},
			Commands: func(k kept) []ui.Command {
				switch {
				case k.item.GetLocal():
					return []ui.Command{ui.Do("Remove", "d", remove, removing{k.item.GetHandle(), kit.Plain(k.item.GetLabel()), kit.Plain(k.item.GetOrigin())})}
				case k.source != nil:
					return managing(k.source, turn, lock, func() { unlock(k.source) })
				}
				return nil
			},
			Detail: func(k kept) element.Node {
				switch {
				case k.item != nil:
					return itemDetail(all, k.item)
				case k.source != nil:
					return sourceDetail(k.source)
				}
				return keyDetail(all.GetKey())
			}}))
	}))
})

// keeping lists the password managers that wait to be unlocked, then the items by kind, then the other password managers and the key.
func keeping(all *vaultv1.ListResponse) []kept {
	var rows, rest []kept
	for _, s := range all.GetSources() {
		if s.GetLocked() {
			rows = append(rows, kept{key: "source:" + s.GetName(), group: "Locked", source: s})
		} else {
			rest = append(rest, kept{key: "source:" + s.GetName(), group: "Password managers", source: s})
		}
	}
	for _, x := range all.GetItems() {
		rows = append(rows, kept{key: "item:" + x.GetSource() + "/" + x.GetHandle(), group: kindOf(all, x), item: x})
	}
	return append(append(rows, rest...), kept{key: "key", group: "This profile's own vault"})
}

func kindOf(all *vaultv1.ListResponse, x *vaultv1.Item) string {
	for _, k := range all.GetKinds() {
		if k.GetKind() == x.GetKind() {
			return k.GetTitle()
		}
	}
	return x.GetKind()
}

// lockable reports whether a password manager holds an unlock that Lock ends.
func lockable(s *vaultv1.Source) bool {
	return s.GetState() == inUse && !s.GetLocked() && !s.GetReady()
}

func sourced(s *vaultv1.Source) ui.Row {
	r := ui.Row{Name: s.GetDisplayName(), Status: s.GetState()}
	switch {
	case s.GetState() == missing:
		r.State, r.Status = ui.Off, "Not installed"
	case s.GetState() == waits:
		r.State, r.Status = ui.Attention, "Needs a setting"
	case s.GetState() == off:
		r.State, r.Status = ui.Off, "Off"
	case s.GetLocked():
		r.State, r.Status = ui.Attention, "Locked"
	case s.GetReady():
		r.State, r.Status = ui.Good, "In use"
	case s.GetState() == inUse:
		r.State, r.Status = ui.Good, "Unlocked"
	}
	return r
}

func managing(s *vaultv1.Source, turn link.Doing[turning, struct{}], lock link.Doing[string, struct{}], unlock func()) []ui.Command {
	stop := ui.Do("Turn off", "t", turn, turning{s.GetName(), false})
	switch s.GetState() {
	case off:
		return []ui.Command{ui.Do("Turn on", "t", turn, turning{s.GetName(), true})}
	case waits:
		return []ui.Command{stop}
	case missing:
		return nil
	}
	switch {
	case s.GetLocked():
		return []ui.Command{ui.Can("Unlock", "u", unlock), stop}
	case lockable(s):
		return []ui.Command{ui.Do("Lock "+s.GetDisplayName(), "l", lock, s.GetName()), stop}
	}
	return []ui.Command{stop}
}

func itemDetail(all *vaultv1.ListResponse, x *vaultv1.Item) element.Node {
	facts := []ui.Fact{{Label: "Kind", Value: kindOf(all, x)}, {Label: "Filled on", Value: kit.Plain(x.GetOrigin())}}
	if x.GetIdentifier() != "" {
		facts = append(facts, ui.Fact{Label: "Signs in as", Value: kit.Plain(x.GetIdentifier())})
	}
	if x.GetOtp() {
		facts = append(facts, ui.Fact{Label: "One-time codes", Value: "Filled in too"})
	}
	facts = append(facts, ui.Fact{Label: "Kept in", Value: kit.Plain(x.GetSource())}, ui.Fact{Label: "Handle", Value: x.GetHandle(), Notes: []string{"What the agent names it by."}})
	said := "The agent fills it in without seeing its secrets, and no client shows them."
	if !x.GetLocal() {
		said += " Change or remove it in " + kit.Plain(x.GetSource()) + "."
	}
	return kit.Stack(ui.Sheet(facts...), ui.Quiet(said, ui.Prose))
}

func sourceDetail(s *vaultv1.Source) element.Node {
	var why []element.Node
	for _, text := range []string{s.GetMissing(), s.GetNeeds()} {
		if text != "" {
			why = append(why, component.Text(text, ui.Prose))
		}
	}
	said := "The agent signs in to websites with the accounts in it."
	switch {
	case s.GetLocked():
		said = "The agent cannot sign in with its accounts until you unlock it."
	case lockable(s):
		said = "Locking it keeps the agent from the accounts in " + s.GetDisplayName() + ". What this profile's own vault holds can still be filled in."
	case s.GetState() != inUse:
		said = "The agent does not use the accounts in it."
	}
	return kit.Stack(append(why, ui.Quiet(said, ui.Prose))...)
}

func keyDetail(k *vaultv1.Key) element.Node {
	facts := []ui.Fact{}
	switch k.GetStorage() {
	case "file":
		facts = append(facts, ui.Fact{Label: "Key file", Value: k.GetPath()})
	case "keychain":
		facts = append(facts, ui.Fact{Label: "Keychain entry", Value: k.GetService() + ", " + k.GetAccount()})
	default:
		facts = append(facts, ui.Fact{Label: "Made", Value: "With the first item", Notes: []string{map[string]string{"file": "In a file beside the vault.", "keychain": "In the keychain."}[k.GetConfigured()]}})
	}
	facts = append(facts, ui.Fact{Label: "Keychain", Value: k.GetKeychain()})
	if k.GetKeychainLeft() != "" {
		facts = append(facts, ui.Fact{Label: "A copy is left", Value: k.GetKeychainLeft(), State: ui.Attention, Notes: []string{"The keychain could not be reached to delete it."}})
	}
	return kit.Stack(ui.Quiet("The profile's own vault is encrypted with this key.", ui.Prose), ui.Sheet(facts...))
}
