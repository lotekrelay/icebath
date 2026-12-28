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

// namedManager returns the password manager with the given name, ignoring case, or nil.
func namedManager(sources []*vaultv1.Source, name string) *vaultv1.Source {
	name = strings.Join(split(name), " ")
	for _, s := range sources {
		if name != "" && (strings.EqualFold(s.GetName(), name) || strings.EqualFold(s.GetDisplayName(), name)) {
			return s
		}
	}
	return nil
}

// unlocked reports whether a password manager was unlocked with its master password.
func unlocked(s *vaultv1.Source) bool {
	return s.GetState() == "on" && !s.GetLocked() && !s.GetReady()
}

// managerState returns a password manager's state in a few words, and the tone to show it in.
func managerState(s *vaultv1.Source) (string, style.Tone) {
	switch s.GetState() {
	case "on":
		switch {
		case s.GetLocked():
			return kit.T("In use, locked"), style.Warning
		case s.GetReady():
			return kit.T("In use"), style.Success
		}
		return kit.T("In use, unlocked"), style.Success
	case "off":
		return kit.T("Off"), style.Neutral
	case "needs_setting":
		return kit.T("Needs a setting"), style.Warning
	case "missing":
		return kit.T("Not installed"), style.Neutral
	}
	return "-", style.Neutral
}

// managerAbout explains how a password manager's state affects the agent and how to change that.
func managerAbout(s *vaultv1.Source) string {
	switch s.GetState() {
	case "on":
		switch {
		case s.GetLocked():
			return kit.T("Unlock it before the agent signs in with its accounts.")
		case s.GetReady():
			return kit.T("It does not need to be unlocked.")
		}
		return kit.T("It stays unlocked until icebath stops or the unlock times out.")
	case "off":
		return kit.T("The agent does not use its accounts.")
	}
	return kit.Or(s.GetNeeds(), s.GetMissing(), "-")
}

// managersProps are the props of managersTab.
type managersProps struct {
	vaultProps
	start string // Password manager to select first
}

// managersTab shows the table of password managers that the vault can read, and explains the selected manager's state.
var managersTab = component.New(func(c *state.Ctx, props managersProps) element.Node {
	d, all := props.desk, props.listed.GetSources()
	chosen, choose := state.UseState(c, props.start)
	at := slices.IndexFunc(all, func(s *vaultv1.Source) bool { return s.GetName() == chosen })
	if at < 0 && len(all) > 0 {
		at, chosen = 0, all[0].GetName()
	}
	var about element.Node
	if at >= 0 && props.whole {
		about = component.Text(managerAbout(all[at]), style.Style{FlexShrink: style.Off})
	}
	return column(
		about,
		lead(kit.Table(kit.TableProps[*vaultv1.Source]{
			Label: kit.T("Password managers"), Items: all, Key: (*vaultv1.Source).GetName, Selected: state.Bind(chosen, choose),
			Empty: kit.T("The vault cannot read any password managers."),
			Columns: []kit.Column[*vaultv1.Source]{
				{Title: kit.T("Password manager"), Width: style.Fr(2), Text: (*vaultv1.Source).GetDisplayName},
				{Title: kit.T("State"), Width: style.Fr(2), Text: func(s *vaultv1.Source) string {
					words, _ := managerState(s)
					return words
				}, Tone: func(s *vaultv1.Source) style.Tone {
					_, tone := managerState(s)
					return tone
				}},
			},
			Actions: func(s *vaultv1.Source) []kit.Action {
				if !props.whole {
					return nil
				}
				return d.managerActions(s)
			},
		})),
	)
})

// managerActions returns the actions for a password manager. A manager that cannot be used right now does not report whether it is
// turned on, so it gets both the action to turn it on and the action to turn it off.
func (d desk) managerActions(s *vaultv1.Source) []kit.Action {
	turn := func(on bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := d.vault().SetSource(ctx, &vaultv1.SetSourceRequest{Profile: d.profile, Name: s.GetName(), On: on})
			if err == nil {
				d.done(answer.GetDisplayName(), answer.GetNote())
			}
			return err
		}
	}
	lock := d.lock(s.GetName(), s.GetDisplayName())
	lock.Hidden = !unlocked(s)
	return []kit.Action{
		{Label: kit.T("Unlock"), Key: "u", Primary: true, Hidden: s.GetState() != "on" || !s.GetLocked(), Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Unlock %s", s.GetDisplayName()), Label: kit.T("Master password"), Secret: true, Optional: true, Yes: kit.T("Unlock"),
				Hint: kit.T("It is kept only in memory and never saved or shown. Leave it empty if you unlock the password manager in its own app."),
				Submit: func(ctx context.Context, master string) error {
					answer, err := d.vault().Unlock(ctx, &vaultv1.UnlockRequest{Profile: d.profile, Name: s.GetName(), MasterPassword: master})
					if err == nil {
						d.done(s.GetDisplayName(), answer.GetNote())
					}
					return err
				},
			})
		}},
		lock,
		{Label: kit.T("Use"), Key: "t", Hidden: s.GetState() == "on",
			Confirm: kit.T("Let the agent sign in to websites with the accounts in %s?", s.GetDisplayName()), Run: turn(true)},
		{Label: kit.T("Stop using"), Key: "s", Tone: style.Warning, Hidden: s.GetState() == "off",
			Confirm: kit.T("Lock %s and stop the agent from signing in with its accounts?", s.GetDisplayName()), Run: turn(false)},
		{Label: kit.T("Open settings"), Key: "g", Do: func() { d.settings("vault." + s.GetName()) }},
	}
}

// lock returns the action that locks a password manager. An empty name locks all of them.
func (d desk) lock(name, title string) kit.Action {
	return kit.Action{Label: kit.T("Lock"), Key: "l", Run: func(ctx context.Context) error {
		answer, err := d.vault().Lock(ctx, &vaultv1.LockRequest{Profile: d.profile, Name: name})
		if err == nil {
			d.done(title, answer.GetNote())
		}
		return err
	}}
}

// keyWords says where the vault key is stored, or that it does not exist yet.
func keyWords(k *vaultv1.Key) string {
	place := func(where string) string {
		if where == "keychain" {
			return kit.T("In the server computer's keychain")
		}
		return kit.T("In a file next to the vault")
	}
	if k.GetStorage() == "none" {
		return kit.T("There is no key yet. It is created with the first item.")
	}
	return place(k.GetStorage())
}

// keyTab shows where the vault key is stored and lets the user move it.
var keyTab = component.New(func(_ *state.Ctx, props vaultProps) element.Node {
	d, k := props.desk, props.listed.GetKey()
	if k == nil {
		return kit.Loading("")
	}
	made := kit.T("In a file next to the vault")
	if k.GetConfigured() == "keychain" {
		made = kit.T("In the keychain")
	}
	path := k.GetPath()
	if k.GetStorage() == "none" {
		path = ""
	}
	return scroll(
		toolbar([]kit.Action{d.moveKey(k, "keychain"), d.moveKey(k, "file")}),
		banners(style.Warning, leftWords(k)),
		kit.Facts(
			kit.Fact{Label: kit.T("Vault key"), Value: keyWords(k)},
			kit.Fact{Label: kit.T("File"), Value: path},
			kit.Fact{Label: kit.T("Keychain service"), Value: k.GetService()},
			kit.Fact{Label: kit.T("Keychain account"), Value: k.GetAccount()},
			kit.Fact{Label: kit.T("Location for new keys"), Value: made},
			kit.Fact{Label: kit.T("Keychain"), Value: k.GetKeychain()},
		),
		kit.Quiet(kit.T("The key opens the encrypted vault. The keychain protects it better from other programs. A key file is included in backups with the vault.")),
	)
})

// leftWords says that moving the key left a copy in the keychain. Without a copy it returns an empty string.
func leftWords(k *vaultv1.Key) string {
	if k.GetKeychainLeft() == "" {
		return ""
	}
	return kit.T("A copy of the key is still in the keychain under %s. Move the key to a file again to remove the copy.", k.GetKeychainLeft())
}

// moveKey returns the action that moves the vault key. It is hidden when the key cannot be moved there right now.
func (d desk) moveKey(k *vaultv1.Key, to string) kit.Action {
	act := kit.Action{Label: kit.T("Keep the key in a file"), Key: "f", Tone: style.Warning,
		Confirm: kit.T("Move the vault key to a file next to the vault? Anyone who can read both files can open the vault.")}
	if to == "keychain" {
		act = kit.Action{Label: kit.T("Keep the key in the keychain"), Key: "c",
			Confirm: kit.T("Move the vault key to the server computer's keychain? Backups will then include the vault without its key.")}
	}
	act.Hidden = !slices.Contains(k.GetMoves(), to)
	act.Run = func(ctx context.Context) error {
		answer, err := d.vault().MoveKey(ctx, &vaultv1.MoveKeyRequest{Profile: d.profile, To: to})
		if err != nil {
			return err
		}
		d.changed()
		k := answer.GetKey()
		var facts element.Node
		if k.GetStorage() != "none" {
			facts = kit.Facts(
				kit.Fact{Label: kit.T("Vault key"), Value: keyWords(k)},
				kit.Fact{Label: kit.T("File"), Value: k.GetPath()},
				kit.Fact{Label: kit.T("Keychain account"), Value: k.GetAccount()},
			)
		}
		d.env.Show(kit.T("Vault key"), column(component.Text(answer.GetNote()), banners(style.Warning, leftWords(k)), facts))
		return nil
	}
	return act
}
