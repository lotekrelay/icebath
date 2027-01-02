package views

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// AccountDialogProps configures the settings dialog of one provider account.
type AccountDialogProps struct {
	Runtime   *rt.Runtime
	Provider  *providerv1.Provider
	Account   *providerv1.Account
	OnRenamed func(to string)
	OnChanged func()
	OnConfirm func(*confirmModelAction)
	OnSignIn  func(engines.SignInRequest)
	OnClose   func()
	OnNotice  func(string)
}

func modelsFormatAuthMethod(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "api_key":
		return "API key"
	case "oauth":
		return "OAuth"
	case "key_env":
		return "Environment variable"
	case "key_cmd":
		return "Key command"
	case "setup_token":
		return "Setup token"
	case "bearer":
		return "Bearer token"
	default:
		return raw
	}
}

// AccountDialog shows one account and runs the actions the server offers for it.
var AccountDialog = component.New(func(c *state.Ctx, p AccountDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	acc := p.Account
	pname, aname := p.Provider.GetName(), acc.GetName()
	provTitle := p.Provider.GetDisplayName()
	if provTitle == "" {
		provTitle = pname
	}
	title := acc.GetTitle()
	if title == "" {
		title = aname
	}
	name, setName := state.UseState(c, title)
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	okMsg, setOkMsg := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		setName(title)
		setErrMsg("")
		setOkMsg("")
		setBusy(false)
		return nil
	}, state.On(pname, aname, title))

	svcs := p.Runtime.Services()
	run := func(fn func(context.Context) (string, error)) {
		if svcs == nil || svcs.Providers == nil || busy {
			return
		}
		setBusy(true)
		setErrMsg("")
		setOkMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
			defer cancel()
			said, err := fn(bg)
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			setOkMsg(strings.TrimSpace(said))
			p.OnChanged()
		}()
	}
	has := func(a providerv1.AccountAction) bool { return slices.Contains(acc.GetActions(), a) }

	dot := t.FGSecondary
	switch acc.GetStatus() {
	case "ready":
		dot = t.Success
	case "limited", "needs_sign_in":
		dot = t.Warning
	case "dead", "unavailable":
		dot = t.Danger
	}
	standing := acc.GetTrouble()
	if standing == "" {
		standing = acc.GetStanding()
	}
	body := []element.Node{kit.DotListRow(t, dot, acc.GetState(), "", standing)}
	if missing := strings.TrimSpace(acc.GetMissing()); missing != "" && missing != standing {
		body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, missing))
	}

	var facts []element.Node
	fact := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		facts = append(facts, component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(18), TextWrap: style.WrapNone, FlexShrink: style.Off}),
			component.Text(value, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
		))
	}
	fact("Identity", acc.GetIdentity())
	fact("Auth method", modelsFormatAuthMethod(acc.GetAuth()))
	fact("Credential", acc.GetCredentialSource())
	fact("Key command", acc.GetKeyCmd())
	fact("Program", acc.GetProgram())
	fact("Fingerprint", acc.GetFingerprint())
	fact("Profile", acc.GetFromProfile())
	if acc.GetRenewable() {
		fact("Auto-refresh", "Supported")
	}
	if acc.GetExpires() != nil {
		fact("Expires", acc.GetExpires().AsTime().Local().Format("Jan 2 15:04"))
	}
	if acc.GetResets() != nil {
		fact("Limit resets", acc.GetResets().AsTime().Local().Format("Jan 2 15:04"))
	}
	if flds := acc.GetFields(); len(flds) > 0 {
		keys := make([]string, 0, len(flds))
		for k := range flds {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			fact(k, flds[k])
		}
	}
	fact("Last error", acc.GetReason())
	if len(facts) > 0 {
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, facts...))
	}

	if has(providerv1.AccountAction_ACCOUNT_ACTION_RENAME) {
		save := func() {
			run(func(bg context.Context) (string, error) {
				resp, err := svcs.Providers.RenameAccount(bg, &providerv1.RenameAccountRequest{Provider: pname, Account: aname, Name: strings.TrimSpace(name)})
				if err != nil {
					return "", err
				}
				p.OnRenamed(resp.GetAccount().GetName())
				return "Renamed to " + resp.GetAccount().GetTitle(), nil
			})
		}
		body = append(body, kit.Hairline(t, 1), component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Name", style.Style{FG: t.FGSecondary}),
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{
								ID:        "acccfg-name",
								FlexGrow:  1,
								FlexBasis: style.Zero,
								MinWidth:  style.Zero,
								Material:  style.Panel,
								Elevation: style.Flat,
								Disabled:  busy,
							},
							Value: state.Bind(name, setName),
						},
						OnSubmit: func(string) { save() },
					},
				}),
				kit.SecondaryBtn("acccfg-name-save", "Rename", style.ToneAuto, save),
			),
		))
	}

	if has(providerv1.AccountAction_ACCOUNT_ACTION_ROTATION) {
		body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Use in rotation", "", "Includes this account when the provider rotates accounts.",
			component.Switch(component.ToggleProps{Field: component.Field[bool]{
				Props: component.Props{ID: "acccfg-rotate", Disabled: busy},
				Value: state.Bind(acc.GetRotate(), func(on bool) {
					run(func(bg context.Context) (string, error) {
						resp, err := svcs.Providers.SetTurns(bg, &providerv1.SetTurnsRequest{Provider: pname, Account: aname, On: on})
						return resp.GetSaid(), err
					})
				}),
			}}), false))
	}

	up, down := has(providerv1.AccountAction_ACCOUNT_ACTION_MOVE_UP), has(providerv1.AccountAction_ACCOUNT_ACTION_MOVE_DOWN)
	if up || down {
		move := func(to int32) {
			run(func(bg context.Context) (string, error) {
				resp, err := svcs.Providers.MoveAccount(bg, &providerv1.MoveAccountRequest{Provider: pname, Account: aname, Priority: to})
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("%s moved to priority #%d", title, resp.GetPriority()+1), nil
			})
		}
		var btns []element.Node
		if up {
			btns = append(btns, kit.SecondaryBtn("acccfg-up", "Up", style.ToneAuto, func() { move(acc.GetPlace() - 1) }))
		}
		if down {
			btns = append(btns, kit.SecondaryBtn("acccfg-down", "Down", style.ToneAuto, func() { move(acc.GetPlace() + 1) }))
		}
		body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "Priority", fmt.Sprintf("#%d", acc.GetPlace()+1), "Accounts are tried in this order.", btns...))
	}

	if has(providerv1.AccountAction_ACCOUNT_ACTION_CLEAR_LIMIT) {
		body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Rate limit", "", "Clears the recorded limit or failure.",
			kit.SecondaryBtn("acccfg-reset", "Clear", style.ToneAuto, func() {
				run(func(bg context.Context) (string, error) {
					resp, err := svcs.Providers.Reset(bg, &providerv1.ResetRequest{Provider: pname, Account: aname})
					if err != nil {
						return "", err
					}
					if resp.GetCleared() == 0 {
						return "No limits to clear", nil
					}
					return "Cleared limits on " + title, nil
				})
			}), false))
	}

	if has(providerv1.AccountAction_ACCOUNT_ACTION_STORE_KEY) {
		body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Environment variable", acc.GetKeyEnv(), "Saves the key in this profile instead.",
			kit.SecondaryBtn("acccfg-keep", "Save key", style.ToneAuto, func() {
				run(func(bg context.Context) (string, error) {
					resp, err := svcs.Providers.KeepKey(bg, &providerv1.KeepKeyRequest{Provider: pname, Account: aname})
					if err != nil {
						return "", err
					}
					return "Saved key for " + resp.GetAccount().GetTitle(), nil
				})
			}), false))
	}

	if has(providerv1.AccountAction_ACCOUNT_ACTION_RENEW) {
		body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Renew credentials", "", "Refreshes the saved token now.",
			kit.SecondaryBtn("acccfg-renew", "Renew", style.ToneAuto, func() {
				run(func(bg context.Context) (string, error) {
					// A key printed by a command has no sign-in, so it is renewed by the provider service.
					if !acc.GetSignsIn() {
						if _, err := svcs.Providers.Renew(bg, &providerv1.RenewRequest{Provider: pname, Account: aname}); err != nil {
							return "", err
						}
						return "Renewed " + title, nil
					}
					if svcs.SignIn == nil {
						return "", errors.New("sign-in service is unavailable")
					}
					resp, err := svcs.SignIn.Renew(bg, &signinv1.RenewRequest{
						Subject: &signinv1.Subject{Kind: icebath.SignInProvider, Name: pname, Account: aname},
					})
					return resp.GetSaid(), err
				})
			}), false))
	}

	if p.OnSignIn != nil && (has(providerv1.AccountAction_ACCOUNT_ACTION_SIGN_IN) || has(providerv1.AccountAction_ACCOUNT_ACTION_EDIT_KEY)) {
		rowTitle, desc, label := "API key", "Replaces the saved API key.", "Replace"
		if acc.GetSignsIn() {
			rowTitle, desc, label = "Sign-in", "Signs in to this account again.", "Sign in"
		}
		body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, rowTitle, "", desc,
			kit.SecondaryBtn("acccfg-signin", label, style.ToneAuto, func() {
				p.OnClose()
				p.OnSignIn(engines.SignInRequest{Kind: icebath.SignInProvider, Name: pname, Account: aname, Title: title})
			}), false))
	}

	if acc.GetFromProfile() == "" {
		if acc.GetSignsIn() {
			body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Sign out", "", "Removes this account and its saved sign-in.",
				kit.SecondaryBtn("acccfg-signout", "Sign out", style.Danger, func() {
					p.OnConfirm(&confirmModelAction{
						ID:      "acccfg-signout-confirm",
						Title:   "Sign out of " + title + "?",
						Message: "Removes the account and its saved sign-in from " + provTitle + ".",
						Label:   "Sign out",
						Run: func() {
							run(func(bg context.Context) (string, error) {
								if svcs.SignIn == nil {
									return "", errors.New("sign-in service is unavailable")
								}
								resp, err := svcs.SignIn.SignOut(bg, &signinv1.SignOutRequest{
									Subject: &signinv1.Subject{Kind: icebath.SignInProvider, Name: pname, Account: aname},
								})
								if err != nil {
									return "", err
								}
								p.Runtime.RefreshProviders()
								if p.OnChanged != nil {
									p.OnChanged()
								}
								p.OnClose()
								if p.OnNotice != nil {
									p.OnNotice(resp.GetSaid())
								}
								return "", nil
							})
						},
					})
				}), false))
		} else if has(providerv1.AccountAction_ACCOUNT_ACTION_REMOVE) {
			body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Remove account", "", "Deletes saved credentials for this account.",
				kit.SecondaryBtn("acccfg-remove", "Remove", style.Danger, func() {
					p.OnConfirm(&confirmModelAction{
						ID:      "acccfg-remove-confirm",
						Title:   "Remove account " + title + "?",
						Message: "Removes saved credentials for " + title + " on " + provTitle + ".",
						Label:   "Remove",
						Run: func() {
							run(func(bg context.Context) (string, error) {
								resp, err := svcs.Providers.RemoveAccount(bg, &providerv1.RemoveAccountRequest{Provider: pname, Account: aname})
								if err != nil {
									return "", err
								}
								p.Runtime.RefreshProviders()
								if p.OnChanged != nil {
									p.OnChanged()
								}
								p.OnClose()
								if p.OnNotice != nil {
									msg := modelsRemoveAccountMsg(title, resp)
									if msg != "" {
										p.OnNotice(msg)
									}
								}
								return "", nil
							})
						},
					})
				}), false))
		}
	}

	if busy {
		body = append(body, kit.LoadingRow(t, "Updating account..."))
	}
	var footer element.Node
	if errMsg != "" {
		footer = component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, kit.StatusRow(t.Danger, t.Danger, errMsg))
	} else if okMsg != "" {
		footer = component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, kit.StatusRow(t.Success, t.FGSecondary, okMsg))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "models-account-dialog",
		Key:        "accdlg-" + pname + ":" + aname,
		Title:      title + " · " + provTitle,
		MaxWidth:   72,
		OnClose:    p.OnClose,
		FooterLeft: footer,
		Actions:    []element.Node{kit.SecondaryBtn("acccfg-close", "Close", style.ToneAuto, p.OnClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

func modelsRemoveAccountMsg(title string, resp *providerv1.RemoveAccountResponse) string {
	if resp == nil {
		return "Removed account " + title
	}
	if s := strings.TrimSpace(resp.GetSaid()); s != "" {
		return s
	}
	parts := []string{"Removed account " + title}
	if len(resp.GetCleared()) > 0 {
		parts = append(parts, "cleared "+strings.Join(resp.GetCleared(), ", "))
	}
	if len(resp.GetNamed()) > 0 {
		parts = append(parts, "updated "+strings.Join(resp.GetNamed(), ", "))
	}
	return strings.Join(parts, " · ")
}
