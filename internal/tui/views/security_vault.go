package views

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// renderVaultSources renders password managers with their on/off switches (VaultService.SetSource).
func renderVaultSources(t style.Theme, p SecurityViewProps, sources []*vaultv1.Source, reload func()) element.Node {
	svcs := p.Runtime.Services()
	var rows []element.Node
	for _, s := range sources {
		src := s
		dot := t.FGDisabled
		meta := "off"
		desc := ""
		switch src.GetState() {
		case "on":
			dot = t.Success
			meta = "on"
			if src.GetLocked() {
				dot = t.Warning
				meta = "locked"
			}
		case "needs_setting":
			dot = t.Warning
			meta = "needs setup"
			desc = src.GetNeeds()
		case "missing":
			meta = "not installed"
			desc = src.GetMissing()
		}
		var right []element.Node
		if st := src.GetState(); (st == "on" || st == "off") && svcs != nil && svcs.Vault != nil {
			right = append(right, component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "vault-src-" + src.GetName()},
					Value: state.Bind(st == "on", func(on bool) {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							resp, err := svcs.Vault.SetSource(bg, &vaultv1.SetSourceRequest{Name: src.GetName(), On: on})
							if p.OnNotice != nil {
								if err != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else {
									p.OnNotice(resp.GetNote())
								}
							}
							reload()
						}()
					}),
				},
			}))
		}
		rows = append(rows, kit.DotListRow(t, dot, src.GetDisplayName(), meta, desc, right...))
	}
	if card := kit.GroupCard(t, "Password managers", "", nil, rows...); card != nil {
		return card
	}
	return nil
}

// renderVaultKey renders where the vault key is stored and the places it can move to.
func renderVaultKey(t style.Theme, key *vaultv1.Key, onMove func(string)) element.Node {
	if key == nil {
		return nil
	}
	meta := key.GetStorage()
	desc := key.GetPath()
	switch key.GetStorage() {
	case "keychain":
		desc = key.GetKeychain()
	case "none":
		meta = "not created yet"
		desc = "Stored in a file with the first item."
		if key.GetConfigured() == "keychain" {
			desc = "Stored in the keychain with the first item."
		}
	}
	if left := key.GetKeychainLeft(); left != "" {
		desc += " · old copy left in the keychain under " + left
	}
	var right []element.Node
	for _, m := range key.GetMoves() {
		to := m
		lbl := "Move to " + to
		if key.GetStorage() == "none" {
			lbl = "Use " + to
		}
		right = append(right, kit.SecondaryBtn("vault-key-"+to, lbl, style.ToneAuto, func() { onMove(to) }))
	}
	return kit.GroupCard(t, "", "", nil, kit.ListRow(t, "Vault key", meta, desc, right...))
}

// renderVaultKeyConfirm asks before the vault key moves (VaultService.MoveKey).
func renderVaultKeyConfirm(t style.Theme, p SecurityViewProps, key *vaultv1.Key, to string, onClose, reload func()) element.Node {
	title := "Move vault key to a file?"
	msg := "The key is saved beside the vault and removed from the system keychain."
	if to == "keychain" {
		title = "Move vault key to the keychain?"
		msg = "The key file is deleted. Backups of this profile will no longer include the key."
	}
	confirmLbl := "Move"
	if key.GetStorage() == "none" {
		title = "Use a file for the vault key?"
		msg = "The key is created beside the vault with the first item."
		if to == "keychain" {
			title = "Use the keychain for the vault key?"
			msg = "The key is created in the system keychain with the first item. Backups of this profile will not include it."
		}
		confirmLbl = "Use " + to
	}
	return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
		ID:           "vault-key-confirm",
		Title:        title,
		Message:      msg,
		ConfirmLabel: confirmLbl,
		ConfirmTone:  style.Primary,
		OnCancel:     onClose,
		OnConfirm: func() {
			onClose()
			svcs := p.Runtime.Services()
			if svcs == nil || svcs.Vault == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
				defer cancel()
				resp, err := svcs.Vault.MoveKey(bg, &vaultv1.MoveKeyRequest{To: to})
				if p.OnNotice != nil {
					if err != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else {
						p.OnNotice(resp.GetNote())
					}
				}
				reload()
			}()
		},
	})
}

// vaultFieldOptions lists the choices of a vault field for a Select.
func vaultFieldOptions(f *vaultv1.Field) []component.Choice[string] {
	var opts []component.Choice[string]
	for _, ch := range f.GetChoices() {
		opts = append(opts, component.Choice[string]{Item: component.Item{Label: ch.GetTitle()}, Value: ch.GetValue()})
	}
	return opts
}

// vaultAddProps configures the new vault item dialog.
type vaultAddProps struct {
	Runtime  *rt.Runtime
	Kinds    []*vaultv1.Kind
	Common   []*vaultv1.Field
	OnClose  func()
	OnSaved  func()
	OnNotice func(string)
}

// vaultAddDialog saves a new item in the profile's vault, one step of fields at a time (VaultService.Add).
var vaultAddDialog = component.New(func(c *state.Ctx, p vaultAddProps) element.Node {
	t := state.Use(c, app.Theme)
	kindIdx, setKindIdx := state.UseState(c, 0)
	step, setStep := state.UseState(c, 0)
	values, setValues := state.UseState(c, map[string]string{})
	busy, setBusy := state.UseState(c, false)
	errText, setErrText := state.UseState(c, "")

	if kindIdx >= len(p.Kinds) {
		return nil
	}
	kind := p.Kinds[kindIdx]
	steps := kind.GetSteps()
	fields := map[string]*vaultv1.Field{}
	for _, f := range p.Common {
		fields[f.GetKey()] = f
	}
	for _, f := range kind.GetFields() {
		fields[f.GetKey()] = f
	}
	setValue := func(key, v string) {
		next := maps.Clone(values)
		next[key] = v
		setValues(next)
	}
	fieldTitle := func(f *vaultv1.Field) string {
		if f.GetKey() == "identifier" {
			for _, ch := range fields["identifier_type"].GetChoices() {
				if ch.GetValue() == values["identifier_type"] {
					return ch.GetTitle()
				}
			}
		}
		return f.GetTitle()
	}
	missing := func(i int) string {
		for _, key := range steps[i].GetKeys() {
			if f := fields[key]; f.GetRequired() && strings.TrimSpace(values[key]) == "" {
				return fieldTitle(f) + " is required."
			}
		}
		return ""
	}
	last := step >= len(steps)-1

	submit := func() {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Vault == nil || len(steps) == 0 {
			return
		}
		if msg := missing(step); msg != "" {
			setErrText(msg)
			return
		}
		if !last {
			setErrText("")
			setStep(step + 1)
			return
		}
		for i := range steps {
			if msg := missing(i); msg != "" {
				setStep(i)
				setErrText(msg)
				return
			}
		}
		req := &vaultv1.AddRequest{Kind: kind.GetKind(), Label: values["label"], Origin: values["origin"], Values: map[string]string{}}
		kept := map[string]string{}
		for key, v := range values {
			if !fields[key].GetSecret() {
				kept[key] = v
			}
			if key != "label" && key != "origin" && v != "" {
				req.Values[key] = v
			}
		}
		setErrText("")
		setBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Vault.Add(bg, req)
			setValues(kept)
			setBusy(false)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			p.OnClose()
			if p.OnNotice != nil {
				p.OnNotice(resp.GetNote())
			}
			p.OnSaved()
		}()
	}

	var body []element.Node
	if step == 0 {
		var opts []component.Choice[string]
		for _, k := range p.Kinds {
			opts = append(opts, component.Choice[string]{Item: component.Item{Label: k.GetTitle(), Description: k.GetAbout()}, Value: k.GetKind()})
		}
		body = append(body, secSelect(t, "vault-add-kind", "Type", "", kind.GetKind(), opts, func(v string) {
			for i, k := range p.Kinds {
				if k.GetKind() == v {
					setKindIdx(i)
				}
			}
			setValues(map[string]string{"label": values["label"], "origin": values["origin"]})
		}))
	}
	if step < len(steps) {
		for i, key := range steps[step].GetKeys() {
			f := fields[key]
			id := "vault-add-" + key
			lbl := fieldTitle(f)
			if !f.GetRequired() {
				lbl += " (optional)"
			}
			if len(f.GetChoices()) > 0 {
				body = append(body, secSelect(t, id, lbl, "", values[key], vaultFieldOptions(f), func(v string) { setValue(key, v) }))
				continue
			}
			hint := strings.TrimSuffix(f.GetAbout(), " Never shown again.")
			switch key {
			case "label":
				hint = "e.g. GitHub work account"
			case "origin":
				hint = "https://example.com"
			}
			body = append(body, secInput(t, secInputProps{
				ID: id, Label: lbl, Placeholder: hint, Secret: f.GetSecret(), Focus: i == 0,
				Value: values[key], Set: func(v string) { setValue(key, v) }, Submit: submit,
			}))
		}
	}
	body = append(body, secErrorPanel(t, errText))

	var actions []element.Node
	if step > 0 {
		actions = append(actions, kit.SecondaryBtn("vault-add-back", "Back", style.ToneAuto, func() {
			setErrText("")
			setStep(step - 1)
		}))
	} else {
		actions = append(actions, kit.SecondaryBtn("vault-add-cancel", "Cancel", style.ToneAuto, p.OnClose))
	}
	lbl := "Next"
	if last {
		lbl = "Save"
	}
	if busy {
		lbl = "Saving..."
	}
	actions = append(actions, kit.PrimaryBtn("vault-add-submit", lbl, style.Primary, submit))

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "vault-add-dialog",
		Title:    "Add vault item",
		Subtitle: fmt.Sprintf("Step %d of %d", step+1, len(steps)),
		MaxWidth: 62,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// vaultItemProps configures the vault item detail dialog.
type vaultItemProps struct {
	Runtime  *rt.Runtime
	Handle   string
	Common   []*vaultv1.Field
	OnClose  func()
	OnSaved  func()
	OnNotice func(string)
}

// vaultItemDialog shows one vault item and edits its fields (VaultService.Item and Change).
var vaultItemDialog = component.New(func(c *state.Ctx, p vaultItemProps) element.Node {
	t := state.Use(c, app.Theme)
	item, setItem := state.UseState[*vaultv1.ItemResponse](c, nil)
	editKey, setEditKey := state.UseState(c, "")
	input, setInput := state.UseState(c, "")
	clearField, setClearField := state.UseState[*vaultv1.Field](c, nil)
	errText, setErrText := state.UseState(c, "")

	load := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Vault == nil {
			return
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		defer cancel()
		resp, err := svcs.Vault.Item(bg, &vaultv1.ItemRequest{Handle: p.Handle})
		if err != nil {
			setErrText(rt.DescribeError(err).Message)
			return
		}
		setItem(resp)
	}
	state.UseEffect(c, func() state.Cleanup {
		go load()
		return nil
	}, state.On(p.Handle))

	change := func(f *vaultv1.Field, value string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Vault == nil {
			return
		}
		setErrText("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Vault.Change(bg, &vaultv1.ChangeRequest{Handle: p.Handle, Field: f.GetKey(), Value: value})
			if f.GetSecret() {
				setInput("")
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setInput("")
			setEditKey("")
			if p.OnNotice != nil {
				p.OnNotice(resp.GetNote())
			}
			load()
			p.OnSaved()
		}()
	}

	if clearField != nil {
		f := clearField
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "vault-item-clear-confirm",
			Title:        "Clear " + strings.ToLower(f.GetTitle()) + "?",
			Message:      "This permanently removes the saved value from " + item.GetItem().GetLabel() + ".",
			ConfirmLabel: "Clear",
			OnCancel:     func() { setClearField(nil) },
			OnConfirm: func() {
				setClearField(nil)
				change(f, "")
			},
		})
	}

	title := p.Handle
	sub := ""
	var rows []element.Node
	if item == nil {
		if errText == "" {
			rows = append(rows, kit.LoadingRow(t, "Loading item..."))
		}
	} else {
		it := item.GetItem()
		title = it.GetLabel()
		sub = fmt.Sprintf("%s · %s · %s", it.GetHandle(), it.GetKind(), it.GetSource())
		if !it.GetLocal() {
			otp := "no"
			if it.GetOtp() {
				otp = "yes"
			}
			rows = append(rows,
				kit.ListRow(t, "Site", "", it.GetOrigin()),
				kit.ListRow(t, "Signs in with", "", it.GetIdentifier()),
				kit.ListRow(t, "One-time codes", "", otp),
			)
		}
		// The server lists the name and site on the item itself.
		var vals []*vaultv1.Value
		if it.GetLocal() {
			common := map[string]string{"label": it.GetLabel(), "origin": it.GetOrigin()}
			for _, f := range p.Common {
				vals = append(vals, &vaultv1.Value{Field: f, Value: common[f.GetKey()], Set: true})
			}
		}
		for _, v := range append(vals, item.GetValues()...) {
			f := v.GetField()
			key := f.GetKey()
			if key == editKey {
				var control element.Node
				save := func() {
					if strings.TrimSpace(input) == "" {
						setErrText("Enter a value.")
						return
					}
					change(f, input)
				}
				if len(f.GetChoices()) > 0 {
					control = secSelect(t, "vault-item-input", f.GetTitle(), "", input, vaultFieldOptions(f), setInput)
				} else {
					control = secInput(t, secInputProps{
						ID: "vault-item-input", Label: f.GetTitle(), Placeholder: strings.TrimSuffix(f.GetAbout(), " Never shown again."), Secret: f.GetSecret(), Focus: true,
						Value: input, Set: setInput, Submit: save,
					})
				}
				rows = append(rows, component.Row(component.Props{Key: "edit-" + key, Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, control),
					kit.SecondaryBtn("vault-item-cancel", "Cancel", style.ToneAuto, func() {
						setInput("")
						setErrText("")
						setEditKey("")
					}),
					kit.PrimaryBtn("vault-item-save", "Save", style.Primary, save),
				))
				continue
			}
			shown := v.GetValue()
			for _, ch := range f.GetChoices() {
				if ch.GetValue() == shown {
					shown = ch.GetTitle()
				}
			}
			switch {
			case !v.GetSet():
				shown = "Not set"
			case f.GetSecret():
				shown = "••••••••"
			}
			var right []element.Node
			if v.GetSet() && !f.GetRequired() {
				right = append(right, kit.PlainBtn("vault-item-clear-"+key, "Clear", t.FGSecondary, false, func() { setClearField(f) }))
			}
			right = append(right, kit.SecondaryBtn("vault-item-edit-"+key, "Edit", style.ToneAuto, func() {
				setErrText("")
				setInput(v.GetValue())
				setEditKey(key)
			}))
			rows = append(rows, kit.ListRow(t, f.GetTitle(), "", shown, right...))
		}
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "vault-item-dialog",
		Title:    title,
		Subtitle: sub,
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.SecondaryBtn("vault-item-close", "Close", style.ToneAuto, p.OnClose)},
	},
		secErrorPanel(t, errText),
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...),
	)
})
