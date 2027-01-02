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
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

func secVaultItemMeta(it *vaultv1.Item) string {
	if it == nil {
		return ""
	}
	var parts []string
	if k := strings.TrimSpace(it.GetKind()); k != "" {
		parts = append(parts, strings.ToUpper(k[:1])+k[1:])
	}
	if s := strings.TrimSpace(it.GetSource()); s != "" {
		parts = append(parts, s)
	}
	return strings.Join(parts, " · ")
}

func secVaultCleanFieldTitle(title string) string {
	if strings.EqualFold(strings.TrimSpace(title), "Signs in with") {
		return "Sign-in method"
	}
	return title
}

func secVaultIsMultiline(f *vaultv1.Field) bool {
	if f == nil || f.GetSecret() {
		return false
	}
	key := strings.ToLower(strings.TrimSpace(f.GetKey()))
	return key == "notes" || key == "note" || key == "address" || strings.Contains(key, "note") || strings.Contains(key, "address")
}

func secVaultCleanKeychainMsg(raw string) string {
	s := strings.TrimSpace(raw)
	low := strings.ToLower(s)
	if strings.Contains(low, "unreachable") || strings.Contains(low, "dial unix") || strings.Contains(low, "dbus") {
		return "System keychain is unavailable in this session."
	}
	return s
}

func secVaultFieldPlaceholder(f *vaultv1.Field) string {
	if f == nil {
		return ""
	}
	switch f.GetKey() {
	case "label":
		return "e.g. GitHub work account"
	case "origin":
		return "https://example.com"
	case "password":
		return "Enter password..."
	case "otp_secret":
		return "Enter authenticator key..."
	}
	about := strings.TrimSpace(f.GetAbout())
	low := strings.ToLower(about)
	if strings.Contains(low, "never shown again") {
		if idx := strings.Index(low, "stored encrypted"); idx == 0 {
			return "Enter " + strings.ToLower(f.GetTitle()) + "..."
		}
		if idx := strings.Index(low, "never shown again"); idx > 0 {
			about = strings.TrimSpace(about[:idx])
			about = strings.TrimRight(about, ".,;:- ")
		} else {
			return "Enter " + strings.ToLower(f.GetTitle()) + "..."
		}
	}
	if about == "" && f.GetSecret() {
		return "Enter " + strings.ToLower(f.GetTitle()) + "..."
	}
	return about
}

// renderVaultSources renders password managers with per-source Unlock/Lock, Settings link, and on/off switches (VaultService.SetSource).
func renderVaultSources(
	t style.Theme,
	p SecurityViewProps,
	sources []*vaultv1.Source,
	onUnlock func(name, title string),
	onLock func(name string),
	reload func(),
) element.Node {
	svcs := p.Runtime.Services()
	var rows []element.Node
	for _, s := range sources {
		src := s
		sname := src.GetName()
		stitle := src.GetDisplayName()
		if stitle == "" {
			stitle = sname
		}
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
			if strings.Contains(strings.ToLower(desc), "browser.use_real_profile") {
				desc = "Enable your browser profile in Settings to reuse saved logins"
			}
		case "missing":
			meta = "not installed"
			desc = src.GetMissing()
		}
		var right []element.Node
		st := src.GetState()
		if st == "on" && svcs != nil && svcs.Vault != nil {
			if src.GetLocked() && onUnlock != nil {
				right = append(right, kit.PrimaryBtn("vault-unlock-src-"+sname, "Unlock", style.Primary, func() {
					onUnlock(sname, stitle)
				}))
			} else if !src.GetLocked() && !src.GetReady() && onLock != nil {
				right = append(right, kit.SecondaryBtn("vault-lock-src-"+sname, "Lock", style.ToneAuto, func() {
					onLock(sname)
				}))
			}
		}
		if st == "needs_setting" && p.OnNavigate != nil {
			target := "browser"
			if strings.Contains(strings.ToLower(src.GetNeeds()), "browser.use_real_profile") {
				target = "browser.use_real_profile"
			}
			right = append(right, kit.SecondaryBtn("vault-src-cfg-"+sname, "Settings", style.ToneAuto, func() {
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: target})
			}))
		}
		if (st == "on" || st == "off" || st == "needs_setting") && svcs != nil && svcs.Vault != nil {
			isOn := st == "on" || st == "needs_setting"
			right = append(right, component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "vault-src-" + sname},
					Value: state.Bind(isOn, func(on bool) {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							resp, err := svcs.Vault.SetSource(bg, &vaultv1.SetSourceRequest{Name: sname, On: on})
							if p.OnNotice != nil {
								if err != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else if note := strings.TrimSpace(resp.GetNote()); note != "" {
									p.OnNotice(note)
								}
							}
							reload()
						}()
					}),
				},
			}))
		}
		rows = append(rows, kit.DotListRow(t, dot, stitle, meta, desc, right...))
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
	var parts []string
	switch key.GetStorage() {
	case "keychain":
		if kc := strings.TrimSpace(key.GetKeychain()); kc != "" {
			parts = append(parts, kc)
		}
		if svc := strings.TrimSpace(key.GetService()); svc != "" {
			acct := strings.TrimSpace(key.GetAccount())
			if acct != "" {
				parts = append(parts, fmt.Sprintf("%s / %s", svc, acct))
			} else {
				parts = append(parts, svc)
			}
		}
	case "none":
		meta = "not created yet"
		if key.GetConfigured() == "keychain" {
			parts = append(parts, "Created in the system keychain when you add the first item.")
		} else {
			parts = append(parts, "Created in a key file next to the vault when you add the first item.")
		}
		if kc := secVaultCleanKeychainMsg(key.GetKeychain()); kc != "" {
			parts = append(parts, kc)
		}
	default:
		if pth := strings.TrimSpace(key.GetPath()); pth != "" {
			parts = append(parts, pth)
		}
		if kc := secVaultCleanKeychainMsg(key.GetKeychain()); kc != "" {
			parts = append(parts, kc)
		}
	}
	if left := strings.TrimSpace(key.GetKeychainLeft()); left != "" {
		parts = append(parts, "Old copy left in keychain under "+left)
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
	return kit.GroupCard(t, "", "", nil, kit.ListRow(t, "Vault key", meta, strings.Join(parts, " · "), right...))
}

// renderVaultKeyConfirm asks before the vault key moves (VaultService.MoveKey).
func renderVaultKeyConfirm(t style.Theme, p SecurityViewProps, key *vaultv1.Key, to string, onClose, reload func()) element.Node {
	title := "Move vault key to a file?"
	msg := "Saves the key next to the vault file and removes it from the system keychain."
	if to == "keychain" {
		title = "Move vault key to the keychain?"
		msg = "Deletes the key file. Backups of this profile will no longer include the key."
	}
	confirmLbl := "Move"
	if key.GetStorage() == "none" {
		title = "Use a file for the vault key?"
		msg = "Creates the key file next to the vault when you add the first item."
		if to == "keychain" {
			title = "Use the keychain for the vault key?"
			msg = "Creates the key in the system keychain when you add the first item. Backups of this profile will not include it."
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
					} else if note := strings.TrimSpace(resp.GetNote()); note != "" {
						p.OnNotice(note)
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
	valueOf := func(key string) string {
		if v, ok := values[key]; ok {
			return v
		}
		if f := fields[key]; f != nil && f.GetRequired() && len(f.GetChoices()) > 0 {
			return f.GetChoices()[0].GetValue()
		}
		return ""
	}
	setValue := func(key, v string) {
		setErrText("")
		next := maps.Clone(values)
		next[key] = v
		setValues(next)
	}
	fieldTitle := func(f *vaultv1.Field) string {
		if f.GetKey() == "identifier" {
			idType := valueOf("identifier_type")
			for _, ch := range fields["identifier_type"].GetChoices() {
				if ch.GetValue() == idType {
					return secVaultCleanFieldTitle(ch.GetTitle())
				}
			}
		}
		return secVaultCleanFieldTitle(f.GetTitle())
	}
	missing := func(i int) string {
		for _, key := range steps[i].GetKeys() {
			if f := fields[key]; f.GetRequired() && strings.TrimSpace(valueOf(key)) == "" {
				return fieldTitle(f) + " is required."
			}
		}
		return ""
	}
	last := step >= len(steps)-1

	closeDialog := func() {
		if busy {
			return
		}
		setValues(map[string]string{})
		setErrText("")
		p.OnClose()
	}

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
		req := &vaultv1.AddRequest{Kind: kind.GetKind(), Label: valueOf("label"), Origin: valueOf("origin"), Values: map[string]string{}}
		kept := map[string]string{}
		for key, f := range fields {
			v := valueOf(key)
			if !f.GetSecret() {
				if _, explicit := values[key]; explicit {
					kept[key] = v
				}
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
				if note := strings.TrimSpace(resp.GetNote()); note != "" {
					p.OnNotice(note)
				}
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
				body = append(body, secSelect(t, id, lbl, "", valueOf(key), vaultFieldOptions(f), func(v string) { setValue(key, v) }))
				continue
			}
			hint := secVaultFieldPlaceholder(f)
			ip := secInputProps{
				ID: id, Label: lbl, Placeholder: hint, Secret: f.GetSecret(), Focus: i == 0,
				Value: valueOf(key), Set: func(v string) { setValue(key, v) }, Submit: submit,
			}
			if secVaultIsMultiline(f) {
				ip.Submit = nil
				body = append(body, secTextArea(t, ip, 5))
			} else {
				body = append(body, secInput(t, ip))
			}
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
		actions = append(actions, kit.SecondaryBtn("vault-add-cancel", "Cancel", style.ToneAuto, closeDialog))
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
		OnClose:  closeDialog,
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
	busy, setBusy := state.UseState(c, false)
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
		setItem(nil)
		setEditKey("")
		setInput("")
		setErrText("")
		setBusy(false)
		go load()
		return nil
	}, state.On(p.Handle))

	closeDialog := func() {
		if busy {
			return
		}
		setInput("")
		setEditKey("")
		setErrText("")
		p.OnClose()
	}

	change := func(f *vaultv1.Field, value string) {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Vault == nil {
			return
		}
		setErrText("")
		setBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Vault.Change(bg, &vaultv1.ChangeRequest{Handle: p.Handle, Field: f.GetKey(), Value: value})
			if f.GetSecret() {
				setInput("")
			}
			setBusy(false)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setInput("")
			setEditKey("")
			if p.OnNotice != nil {
				if note := strings.TrimSpace(resp.GetNote()); note != "" {
					p.OnNotice(note)
				}
			}
			load()
			p.OnSaved()
		}()
	}

	var confirmDlg element.Node
	if clearField != nil {
		f := clearField
		confirmDlg = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "vault-item-clear-confirm",
			Title:        "Clear " + strings.ToLower(secVaultCleanFieldTitle(f.GetTitle())) + "?",
			Message:      "This permanently removes the saved value from " + item.GetItem().GetLabel() + ".",
			ConfirmLabel: "Clear",
			OnCancel:     func() { setClearField(nil) },
			OnConfirm: func() {
				setClearField(nil)
				change(f, "")
			},
		})
	}

	title := "Vault item"
	sub := ""
	var rows []element.Node
	addRow := func(n element.Node) {
		if len(rows) > 0 {
			rows = append(rows, kit.Hairline(t, 1))
		}
		rows = append(rows, n)
	}
	if item == nil {
		if errText == "" {
			rows = append(rows, kit.LoadingRow(t, "Loading item..."))
		}
	} else {
		it := item.GetItem()
		title = it.GetLabel()
		sub = secVaultItemMeta(it)
		if !it.GetLocal() {
			if origin := strings.TrimSpace(it.GetOrigin()); origin != "" {
				addRow(kit.ListRow(t, "Site", "", origin))
			}
			isLogin := strings.EqualFold(it.GetKind(), "login")
			if isLogin || strings.TrimSpace(it.GetIdentifier()) != "" {
				addRow(kit.ListRow(t, "Sign-in method", "", it.GetIdentifier()))
			}
			if isLogin || it.GetOtp() {
				otp := "No"
				if it.GetOtp() {
					otp = "Yes"
				}
				addRow(kit.ListRow(t, "One-time codes", "", otp))
			}
		}
		// Resolve the dynamic title of "identifier" from the item's identifier_type choice.
		identifierLabel := ""
		for _, v := range item.GetValues() {
			if v.GetField().GetKey() == "identifier_type" {
				for _, ch := range v.GetField().GetChoices() {
					if ch.GetValue() == v.GetValue() && ch.GetTitle() != "" {
						identifierLabel = secVaultCleanFieldTitle(ch.GetTitle())
					}
				}
			}
		}
		fieldLabel := func(f *vaultv1.Field) string {
			if f.GetKey() == "identifier" && identifierLabel != "" {
				return identifierLabel
			}
			return secVaultCleanFieldTitle(f.GetTitle())
		}
		// The server lists the name and site on the item itself.
		var vals []*vaultv1.Value
		if it.GetLocal() {
			common := map[string]string{"label": it.GetLabel(), "origin": it.GetOrigin()}
			for _, f := range p.Common {
				vals = append(vals, &vaultv1.Value{Field: f, Value: common[f.GetKey()], Set: true})
			}
		}
		setInputClear := func(v string) {
			setErrText("")
			setInput(v)
		}
		for _, v := range append(vals, item.GetValues()...) {
			f := v.GetField()
			key := f.GetKey()
			fTitle := fieldLabel(f)
			if key == editKey {
				var control element.Node
				save := func() {
					if busy {
						return
					}
					if strings.TrimSpace(input) == "" {
						setErrText("Enter a value.")
						return
					}
					change(f, input)
				}
				if len(f.GetChoices()) > 0 {
					control = secSelect(t, "vault-item-input", fTitle, "", input, vaultFieldOptions(f), setInputClear)
				} else if secVaultIsMultiline(f) {
					control = secTextArea(t, secInputProps{
						ID: "vault-item-input", Label: fTitle, Placeholder: secVaultFieldPlaceholder(f), Focus: true,
						Value: input, Set: setInputClear,
					}, 5)
				} else {
					control = secInput(t, secInputProps{
						ID: "vault-item-input", Label: fTitle, Placeholder: secVaultFieldPlaceholder(f), Secret: f.GetSecret(), Focus: true,
						Value: input, Set: setInputClear, Submit: save,
					})
				}
				saveLbl := "Save"
				if busy {
					saveLbl = "Saving..."
				}
				addRow(component.Row(component.Props{Key: "edit-" + key, Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, control),
					kit.SecondaryBtn("vault-item-cancel", "Cancel", style.ToneAuto, func() {
						if busy {
							return
						}
						setInput("")
						setErrText("")
						setEditKey("")
					}),
					kit.PrimaryBtn("vault-item-save", saveLbl, style.Primary, save),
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
				right = append(right, kit.PlainBtn("vault-item-clear-"+key, "Clear", t.FGSecondary, false, func() {
					if !busy {
						setClearField(f)
					}
				}))
			}
			right = append(right, kit.SecondaryBtn("vault-item-edit-"+key, "Edit", style.ToneAuto, func() {
				if busy {
					return
				}
				setErrText("")
				setInput(v.GetValue())
				setEditKey(key)
			}))
			addRow(kit.ListRow(t, fTitle, "", shown, right...))
		}
	}

	mainDlg := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "vault-item-dialog",
		Key:      "vault-item-" + p.Handle,
		Title:    title,
		Subtitle: sub,
		MaxWidth: 68,
		OnClose:  closeDialog,
		Actions:  []element.Node{kit.SecondaryBtn("vault-item-close", "Close", style.ToneAuto, closeDialog)},
	},
		secErrorPanel(t, errText),
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...),
	)
	return component.Col(component.Props{}, mainDlg, confirmDlg)
})
