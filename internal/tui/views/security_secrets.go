package views

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// secretAction is the open secret source dialog: setup, token, forget, preview, bind or unbind.
type secretAction struct {
	Kind    string
	Source  *secretsv1.Source
	Binding *secretsv1.Binding
}

// secretSourceMenu renders the setup button of a source with its other actions in a menu.
func secretSourceMenu(p SecurityViewProps, src *secretsv1.Source, all []*secretsv1.Source, open func(*secretAction), reload func()) element.Node {
	name := src.GetName()
	opt := func(id, label string, run func()) kit.SplitOption {
		return kit.SplitOption{ID: id, Label: label, Run: run}
	}
	var opts []kit.SplitOption
	if src.GetShape() == "mapped" {
		opts = append(opts, opt("bind", "Add variable", func() { open(&secretAction{Kind: "bind", Source: src}) }))
	}
	opts = append(opts, opt("preview", "Preview load", func() { open(&secretAction{Kind: "preview", Source: src}) }))
	if src.GetTokenEnv() != "" {
		opts = append(opts, opt("token", "Save token", func() { open(&secretAction{Kind: "token", Source: src}) }))
		if src.GetTokenSet() {
			opts = append(opts, opt("forget", "Remove token", func() { open(&secretAction{Kind: "forget", Source: src}) }))
		}
	}

	// Mapped sources always load before bulk sources, so a source only moves among its own shape.
	names := make([]string, len(all))
	at := 0
	for i, s := range all {
		names[i] = s.GetName()
		if s.GetName() == name {
			at = i
		}
	}
	move := func(to int) func() {
		return func() {
			names[at], names[to] = names[to], names[at]
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				resp, err := p.Runtime.Services().Secrets.Reorder(bg, &secretsv1.ReorderRequest{Names: names})
				if p.OnNotice != nil {
					if err != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else {
						p.OnNotice(resp.GetNote())
					}
				}
				reload()
			}()
		}
	}
	if at > 0 && all[at-1].GetShape() == src.GetShape() {
		opts = append(opts, opt("up", "Move up", move(at-1)))
	}
	if at < len(all)-1 && all[at+1].GetShape() == src.GetShape() {
		opts = append(opts, opt("down", "Move down", move(at+1)))
	}

	return kit.SplitButton(kit.SplitButtonProps{
		ID:        "secsrc-setup-" + name,
		Label:     "Set up",
		OnDefault: func() { open(&secretAction{Kind: "setup", Source: src}) },
		Options:   opts,
	})
}

// renderSecretBindings renders the variables each mapped source fills.
func renderSecretBindings(t style.Theme, sources []*secretsv1.Source, open func(*secretAction)) []element.Node {
	var cards []element.Node
	for _, s := range sources {
		src := s
		var rows []element.Node
		for _, b := range src.GetBindings() {
			bind := b
			id := src.GetName() + "-" + bind.GetVariable()
			rows = append(rows, kit.ListRow(t, bind.GetVariable(), "", bind.GetReference(),
				kit.SecondaryBtn("secsrc-edit-"+id, "Edit", style.ToneAuto, func() {
					open(&secretAction{Kind: "bind", Source: src, Binding: bind})
				}),
				kit.SecondaryBtn("secsrc-unbind-"+id, "Remove", style.Danger, func() {
					open(&secretAction{Kind: "unbind", Source: src, Binding: bind})
				}),
			))
		}
		if card := kit.GroupCard(t, src.GetLabel()+" variables", fmt.Sprintf("%d", len(rows)), nil, rows...); card != nil {
			cards = append(cards, card)
		}
	}
	return cards
}

// renderSecretDialog renders the dialog for the open secret source action.
func renderSecretDialog(t style.Theme, p SecurityViewProps, act *secretAction, onClose, reload func()) element.Node {
	props := secretDialogProps{Runtime: p.Runtime, Source: act.Source, Binding: act.Binding, OnClose: onClose, OnSaved: reload, OnNotice: p.OnNotice}
	name, label := act.Source.GetName(), act.Source.GetLabel()

	remove := func(call func(context.Context) (*secretsv1.ChangeResponse, error)) func() {
		return func() {
			onClose()
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				resp, err := call(bg)
				if p.OnNotice != nil {
					if err != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else {
						p.OnNotice(resp.GetNote())
					}
				}
				reload()
			}()
		}
	}

	switch act.Kind {
	case "setup":
		return secretSetupDialog(props)
	case "token":
		return secretTokenDialog(props)
	case "preview":
		return secretPreviewDialog(props)
	case "bind":
		return secretBindDialog(props)
	case "unbind":
		variable := act.Binding.GetVariable()
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "secsrc-unbind-confirm",
			Title:        "Remove " + variable + "?",
			Message:      label + " will no longer set this variable. The item in " + label + " is kept.",
			ConfirmLabel: "Remove",
			OnCancel:     onClose,
			OnConfirm: remove(func(ctx context.Context) (*secretsv1.ChangeResponse, error) {
				return p.Runtime.Services().Secrets.Unbind(ctx, &secretsv1.UnbindRequest{Name: name, Variable: variable})
			}),
		})
	case "forget":
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "secsrc-forget-confirm",
			Title:        "Remove " + label + " token?",
			Message:      "This permanently removes the token from this profile's keys file.",
			ConfirmLabel: "Remove",
			OnCancel:     onClose,
			OnConfirm: remove(func(ctx context.Context) (*secretsv1.ChangeResponse, error) {
				return p.Runtime.Services().Secrets.Forget(ctx, &secretsv1.ForgetRequest{Name: name})
			}),
		})
	}
	return nil
}

// secretDialogProps configures the dialogs of one secret source.
type secretDialogProps struct {
	Runtime  *rt.Runtime
	Source   *secretsv1.Source
	Binding  *secretsv1.Binding
	OnClose  func()
	OnSaved  func()
	OnNotice func(string)
}

func secretRefusal(ref *secretsv1.Refusal, remedy string) string {
	msg := strings.TrimSpace(ref.GetText() + " " + ref.GetRemedy())
	if ref.GetRemedy() == "" && remedy != "" {
		msg = strings.TrimSpace(msg + " " + remedy)
	}
	if msg == "" {
		msg = "The source refused these values."
	}
	return msg
}

// secretOutcomeRows lists what a load does with each variable.
func secretOutcomeRows(t style.Theme, resp *secretsv1.PreviewResponse) []element.Node {
	var rows []element.Node
	for _, w := range resp.GetWarnings() {
		rows = append(rows, kit.StatusRow(t.Warning, t.FGSecondary, w))
	}
	for _, o := range resp.GetOutcomes() {
		dot := t.FGDisabled
		switch o.GetAction() {
		case secretsv1.Action_ACTION_EXPORT, secretsv1.Action_ACTION_EXPORTED:
			dot = t.Success
		case secretsv1.Action_ACTION_OVERRIDE, secretsv1.Action_ACTION_OVERRODE:
			dot = t.Warning
		case secretsv1.Action_ACTION_UNRESOLVED, secretsv1.Action_ACTION_SKIP_INVALID:
			dot = t.Danger
		}
		rows = append(rows, kit.DotListRow(t, dot, o.GetName(), o.GetSaid(), ""))
	}
	return rows
}

// secretTypedValue marks a setup field whose value is typed instead of chosen.
const secretTypedValue = "\x00typed"

// secretSetupDialog sets a source up with the fields the server lists (SecretService.SetupForm and Setup).
var secretSetupDialog = component.New(func(c *state.Ctx, p secretDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	form, setForm := state.UseState[*secretsv1.SetupFormResponse](c, nil)
	values, setValues := state.UseState(c, map[string]string{})
	typed, setTyped := state.UseState(c, map[string]bool{})
	advanced, setAdvanced := state.UseState(c, false)
	busy, setBusy := state.UseState(c, "Loading setup...")
	errText, setErrText := state.UseState(c, "")
	done, setDone := state.UseState[*secretsv1.SetupResponse](c, nil)

	name := p.Source.GetName()
	label := p.Source.GetLabel()

	loadForm := func(vals map[string]string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Secrets == nil {
			return
		}
		go func() {
			// Listing choices can install the source's own program.
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			resp, err := svcs.Secrets.SetupForm(bg, &secretsv1.SetupFormRequest{Name: name, Values: vals})
			setBusy("")
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setForm(resp)
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		loadForm(nil)
		return nil
	}, state.On(name))

	setValue := func(key, v string) {
		next := maps.Clone(values)
		next[key] = v
		setValues(next)
	}

	submit := func() {
		svcs := p.Runtime.Services()
		if busy != "" || form == nil || svcs == nil || svcs.Secrets == nil {
			return
		}
		sent := maps.Clone(values)
		kept := maps.Clone(values)
		for _, f := range form.GetFields() {
			v, changed := values[f.GetKey()]
			if f.GetRequired() && (changed && strings.TrimSpace(v) == "" || !changed && !f.GetSet()) {
				setErrText(f.GetTitle() + " is required.")
				return
			}
			if f.GetSecret() {
				delete(kept, f.GetKey())
			}
		}
		setErrText("")
		setBusy("Setting up...")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			resp, err := svcs.Secrets.Setup(bg, &secretsv1.SetupRequest{Name: name, Values: sent})
			setValues(kept)
			setBusy("")
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			if !resp.GetDone() {
				setErrText(secretRefusal(resp.GetRefusal(), ""))
				return
			}
			setDone(resp)
			p.OnSaved()
		}()
	}

	var body []element.Node
	var actions []element.Node
	var footer element.Node
	switch {
	case done != nil:
		msg := done.GetNote()
		if msg == "" {
			msg = label + " is on."
		}
		body = append(body, kit.StatusRow(t.Success, t.Success, msg))
		if done.GetIdentity() != "" {
			body = append(body, component.Text("Signed in as "+done.GetIdentity(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if done.GetSavedToken() {
			body = append(body, component.Text("Token saved to "+done.GetEnvPath(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		} else if done.GetEnvToken() {
			body = append(body, component.Text("Using the token in "+done.GetTokenEnv(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if rows := secretOutcomeRows(t, done.GetPreview()); len(rows) > 0 {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...))
		}
		actions = append(actions, kit.PrimaryBtn("secsrc-setup-done", "Done", style.Primary, p.OnClose))

	case form == nil:
		if busy != "" {
			body = append(body, kit.LoadingRow(t, busy))
		}
		actions = append(actions, kit.SecondaryBtn("secsrc-setup-cancel", "Cancel", style.ToneAuto, p.OnClose))

	case len(form.GetFields()) == 0:
		body = append(body, component.Text(form.GetNote(), style.Style{FG: t.FG, TextWrap: style.WrapWord}))
		actions = append(actions, kit.SecondaryBtn("secsrc-setup-cancel", "Close", style.ToneAuto, p.OnClose))

	default:
		lists, hasAdvanced := false, false
		for i, f := range form.GetFields() {
			key := f.GetKey()
			lists = lists || len(f.GetChoices()) > 0 || f.GetNote() != "" || f.GetRefusal() != nil
			hasAdvanced = hasAdvanced || f.GetAdvanced()
			if f.GetAdvanced() && !advanced {
				continue
			}
			lbl := f.GetTitle()
			if !f.GetRequired() {
				lbl += " (optional)"
			}
			value, changed := values[key]
			if !changed {
				value = f.GetValue()
			}
			id := "secsrc-field-" + key
			if len(f.GetChoices()) > 0 && !typed[key] {
				other := "Other value"
				listed := false
				var opts []component.Choice[string]
				for _, ch := range f.GetChoices() {
					if ch.GetTyped() {
						other = ch.GetTitle()
						continue
					}
					if ch.GetCurrent() && !changed {
						value = ch.GetValue()
					}
					listed = listed || ch.GetValue() == value
					opts = append(opts, component.Choice[string]{Item: component.Item{ID: "choice-" + ch.GetValue(), Label: ch.GetTitle(), Description: ch.GetAbout()}, Value: ch.GetValue()})
				}
				if !listed && value != "" {
					opts = append(opts, component.Choice[string]{Item: component.Item{Label: value}, Value: value})
				}
				opts = append(opts, component.Choice[string]{Item: component.Item{ID: "typed", Label: other}, Value: secretTypedValue})
				body = append(body, secSelect(t, id, lbl, f.GetAbout(), value, opts, func(v string) {
					if v == secretTypedValue {
						next := maps.Clone(typed)
						next[key] = true
						setTyped(next)
						setValue(key, "")
						return
					}
					setValue(key, v)
				}))
			} else {
				hint := ""
				if f.GetSecret() && f.GetSet() {
					hint = "Saved. Type to replace."
				}
				body = append(body, secInput(t, secInputProps{
					ID: id, Label: lbl, Hint: f.GetAbout(), Placeholder: hint, Secret: f.GetSecret(), Focus: i == 0 || typed[key],
					Value: value, Set: func(v string) { setValue(key, v) }, Submit: submit,
				}))
			}
			if f.GetNote() != "" {
				body = append(body, component.Text(f.GetNote(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			if f.GetRefusal() != nil {
				body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, secretRefusal(f.GetRefusal(), "")))
			}
		}
		if busy != "" {
			body = append(body, kit.LoadingRow(t, busy))
		}
		if hasAdvanced {
			advLbl := "Advanced"
			if advanced {
				advLbl = "Hide advanced"
			}
			footer = kit.PlainBtn("secsrc-setup-advanced", advLbl, t.FGSecondary, false, func() { setAdvanced(!advanced) })
		}
		actions = append(actions, kit.SecondaryBtn("secsrc-setup-cancel", "Cancel", style.ToneAuto, p.OnClose))
		if busy == "" {
			if lists {
				actions = append(actions, kit.SecondaryBtn("secsrc-setup-refresh", "Refresh", style.ToneAuto, func() {
					setErrText("")
					setBusy("Loading choices...")
					loadForm(maps.Clone(values))
				}))
			}
			actions = append(actions, kit.PrimaryBtn("secsrc-setup-submit", "Set up", style.Primary, submit))
		}
	}
	body = append(body, secErrorPanel(t, errText))

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "secsrc-setup-dialog",
		Title:      "Set up " + label,
		MaxWidth:   68,
		OnClose:    p.OnClose,
		FooterLeft: footer,
		Actions:    actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// secretTokenDialog saves a source's access token (SecretService.SaveToken).
var secretTokenDialog = component.New(func(c *state.Ctx, p secretDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	token, setToken := state.UseState(c, "")
	verify, setVerify := state.UseState(c, true)
	busy, setBusy := state.UseState(c, false)
	errText, setErrText := state.UseState(c, "")

	submit := func() {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Secrets == nil {
			return
		}
		sent := strings.TrimSpace(token)
		if sent == "" {
			setErrText("Token is required.")
			return
		}
		setErrText("")
		setBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			resp, err := svcs.Secrets.SaveToken(bg, &secretsv1.SaveTokenRequest{Name: p.Source.GetName(), Token: sent, Verify: verify})
			setToken("")
			setBusy(false)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			if !resp.GetSaved() {
				setErrText(secretRefusal(resp.GetRefusal(), resp.GetRemedy()))
				return
			}
			msg := []string{"Saved " + p.Source.GetLabel() + " token."}
			if resp.GetIdentity() != "" {
				msg = append(msg, "Signed in as "+resp.GetIdentity()+".")
			}
			if resp.GetNote() != "" {
				msg = append(msg, resp.GetNote())
			}
			msg = append(msg, resp.GetWarnings()...)
			if resp.GetRemedy() != "" {
				msg = append(msg, resp.GetRemedy())
			}
			p.OnClose()
			if p.OnNotice != nil {
				p.OnNotice(strings.Join(msg, " "))
			}
			p.OnSaved()
		}()
	}

	hint := "Enter token..."
	if p.Source.GetTokenSet() {
		hint = "Saved. Type to replace."
	}
	body := []element.Node{
		secInput(t, secInputProps{
			ID: "secsrc-token-input", Label: "Token", Hint: p.Source.GetTokenHelp(), Placeholder: hint, Secret: true, Focus: true,
			Value: token, Set: setToken, Submit: submit,
		}),
		kit.SettingRow(t, "Verify token", "", "Sign in with the token before saving it.", component.Switch(component.ToggleProps{
			Field: component.Field[bool]{Props: component.Props{ID: "secsrc-token-verify"}, Value: state.Bind(verify, setVerify)},
		}), false),
		secErrorPanel(t, errText),
	}
	saveLbl := "Save"
	if busy {
		saveLbl = "Saving..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "secsrc-token-dialog",
		Title:    p.Source.GetLabel() + " token",
		MaxWidth: 62,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("secsrc-token-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("secsrc-token-save", saveLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// secretPreviewDialog shows what a load does with each variable and applies it (SecretService.Preview).
var secretPreviewDialog = component.New(func(c *state.Ctx, p secretDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	resp, setResp := state.UseState[*secretsv1.PreviewResponse](c, nil)
	busy, setBusy := state.UseState(c, true)
	applied, setApplied := state.UseState(c, false)
	errText, setErrText := state.UseState(c, "")

	run := func(apply bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Secrets == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			got, err := svcs.Secrets.Preview(bg, &secretsv1.PreviewRequest{Name: p.Source.GetName(), Apply: apply})
			setBusy(false)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setResp(got)
			if apply {
				setApplied(true)
				p.OnSaved()
			}
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		run(false)
		return nil
	}, state.On(p.Source.GetName()))

	var body []element.Node
	if busy {
		body = append(body, kit.LoadingRow(t, "Loading secrets..."))
	} else if resp != nil {
		rows := secretOutcomeRows(t, resp)
		if len(resp.GetOutcomes()) == 0 {
			rows = append(rows, component.Text("No variables to load", style.Style{FG: t.FGSecondary}))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...))
	}
	body = append(body, secErrorPanel(t, errText))

	sub := "Variables the next load sets"
	if applied {
		sub = "Applied to this profile"
	}
	actions := []element.Node{kit.SecondaryBtn("secsrc-preview-close", "Close", style.ToneAuto, p.OnClose)}
	if !busy && !applied && len(resp.GetOutcomes()) > 0 {
		actions = append(actions, kit.PrimaryBtn("secsrc-preview-apply", "Apply now", style.Primary, func() {
			setErrText("")
			setBusy(true)
			run(true)
		}))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "secsrc-preview-dialog",
		Title:    "Preview " + p.Source.GetLabel(),
		Subtitle: sub,
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// secretBindDialog adds or edits one variable of a mapped source (SecretService.Bind and Rename).
var secretBindDialog = component.New(func(c *state.Ctx, p secretDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	oldVar, oldRef := p.Binding.GetVariable(), p.Binding.GetReference()
	variable, setVariable := state.UseState(c, oldVar)
	reference, setReference := state.UseState(c, oldRef)
	errText, setErrText := state.UseState(c, "")

	submit := func() {
		svcs := p.Runtime.Services()
		v, ref := strings.TrimSpace(variable), strings.TrimSpace(reference)
		if svcs == nil || svcs.Secrets == nil {
			return
		}
		if v == "" || ref == "" {
			setErrText("Variable and reference are required.")
			return
		}
		setErrText("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			note := ""
			// The reference is saved first, so a refused reference leaves the old name in place.
			target := oldVar
			if target == "" {
				target = v
			}
			if ref != oldRef {
				resp, err := svcs.Secrets.Bind(bg, &secretsv1.BindRequest{Name: p.Source.GetName(), Variable: target, Reference: ref, Add: oldVar == ""})
				if err != nil {
					setErrText(rt.DescribeError(err).Message)
					return
				}
				note = resp.GetNote()
			}
			if target != v {
				resp, err := svcs.Secrets.Rename(bg, &secretsv1.RenameRequest{Name: p.Source.GetName(), Variable: target, To: v})
				if err != nil {
					setErrText(rt.DescribeError(err).Message)
					p.OnSaved()
					return
				}
				note = resp.GetNote()
			}
			p.OnClose()
			if note != "" && p.OnNotice != nil {
				p.OnNotice(note)
			}
			p.OnSaved()
		}()
	}

	title := "Add variable"
	if oldVar != "" {
		title = "Edit " + oldVar
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "secsrc-bind-dialog",
		Title:    title,
		Subtitle: p.Source.GetLabel(),
		MaxWidth: 62,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("secsrc-bind-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("secsrc-bind-save", "Save", style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1},
		secInput(t, secInputProps{ID: "secsrc-bind-var", Label: "Variable", Placeholder: "OPENAI_API_KEY", Focus: true, Value: variable, Set: setVariable, Submit: submit}),
		secInput(t, secInputProps{ID: "secsrc-bind-ref", Label: "Reference", Hint: p.Source.GetFind(), Placeholder: p.Source.GetExample(), Value: reference, Set: setReference, Submit: submit}),
		secErrorPanel(t, errText),
	))
})
