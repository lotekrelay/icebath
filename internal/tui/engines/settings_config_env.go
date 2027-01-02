package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// envVarLimit bounds how many variables a search lists at once before expanding.
const envVarLimit = 20

// setLooksSecretVar reports whether an environment variable name typically holds a credential.
func setLooksSecretVar(name string) bool {
	u := strings.ToUpper(strings.TrimSpace(name))
	if u == "" {
		return false
	}
	for _, tok := range []string{"KEY", "SECRET", "TOKEN", "PASSWORD", "PASSWD", "CREDENTIAL", "AUTH", "PRIVATE"} {
		if strings.Contains(u, tok) {
			return true
		}
	}
	return false
}

type environmentData struct {
	Rev        uint64
	Loaded     bool
	Busy       bool
	Err        string
	Check      *configv1.CheckResponse
	Show       *configv1.ShowResponse
	Files      *configv1.FilesResponse
	LookupBusy bool
	LookupKey  string
	LookupRes  *configv1.ValueResponse
	LookupErr  string
	Consent    string
	ConsentDo  func()
}

// EnvironmentPanelProps configures the Environment settings page.
type EnvironmentPanelProps struct {
	Runtime   *rt.Runtime
	Editing   bool // the raw file editor is open
	Compact   bool
	Embedded  bool
	OnEdit    func(kind string)
	OnChanged func()
	OnNotice  func(string)
}

// EnvironmentPanel shows the settings files and their problems, saved keys, chat apps, skill values, and .env variables.
var EnvironmentPanel = component.New(func(c *state.Ctx, p EnvironmentPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(environmentData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	filter, setFilter := state.UseState(c, "")
	showAllVars, setShowAllVars := state.UseState(c, false)
	varOpen, setVarOpen := state.UseState(c, false)
	varTarget, setVarTarget := state.UseState[*configv1.Variable](c, nil)
	varName, setVarName := state.UseState(c, "")
	varValue, setVarValue := state.UseState(c, "")
	varReveal, setVarReveal := state.UseState(c, false)
	removing, setRemoving := state.UseState(c, "")
	lookupKey, setLookupKey := state.UseState(c, "")
	rawEditKind, setRawEditKind := state.UseState(c, "")

	updateData := func(fn func(*environmentData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}

	svcs := p.Runtime.Services()
	reload := func() {
		if svcs == nil || svcs.Config == nil {
			updateData(func(d *environmentData) { d.Loaded = true })
			return
		}
		updateData(func(d *environmentData) { d.Busy = true })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			check, err := svcs.Config.Check(bg, &configv1.CheckRequest{})
			if err != nil {
				notice(rt.DescribeError(err).Message)
			}
			show, _ := svcs.Config.Show(bg, &configv1.ShowRequest{})
			files, _ := svcs.Config.Files(bg, &configv1.FilesRequest{})
			updateData(func(d *environmentData) {
				d.Loaded, d.Busy = true, false
				d.Check, d.Show, d.Files = check, show, files
			})
		}()
	}

	editing := p.Editing || rawEditKind != ""
	state.UseEffect(c, func() state.Cleanup {
		if !editing {
			reload()
		}
		return nil
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress, editing))

	// run executes one change and asks for consent when the server requires it.
	// When inlineErr is true (modal open displaying data.Err), errors render inline without a duplicate top toast.
	run := func(inlineErr bool, call func(bg context.Context, consented bool) (string, error)) {
		if svcs == nil || svcs.Config == nil {
			return
		}
		var attempt func(consented bool)
		attempt = func(consented bool) {
			updateData(func(d *environmentData) { d.Err, d.Consent, d.ConsentDo = "", "", nil })
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				note, err := call(bg, consented)
				if err != nil {
					desc := rt.DescribeError(err)
					if desc.NeedsConsent && !consented {
						updateData(func(d *environmentData) { d.Consent, d.ConsentDo = desc.Message, func() { attempt(true) } })
						return
					}
					updateData(func(d *environmentData) { d.Err = desc.Message })
					if !inlineErr {
						notice(desc.Message)
					}
					return
				}
				setVarOpen(false)
				notice(note)
				reload()
				if p.OnChanged != nil {
					p.OnChanged()
				}
			}()
		}
		attempt(false)
	}

	openVar := func(v *configv1.Variable) {
		updateData(func(d *environmentData) { d.Err = "" })
		setVarTarget(v)
		setVarName(v.GetName())
		setVarValue("")
		setVarReveal(false)
		setVarOpen(true)
	}
	saveVar := func() {
		name, value := strings.TrimSpace(varName), varValue
		if name == "" || value == "" {
			updateData(func(d *environmentData) { d.Err = "Name and value are required." })
			return
		}
		encoded, err := icebath.EncodeValue(value)
		if err != nil {
			updateData(func(d *environmentData) { d.Err = err.Error() })
			return
		}
		run(true, func(bg context.Context, consented bool) (string, error) {
			resp, err := svcs.Config.Set(bg, &configv1.SetRequest{Key: name, Value: encoded, Consented: consented})
			if err != nil {
				return "", err
			}
			return cmp.Or(resp.GetNote(), "Saved "+name), nil
		})
	}
	unset := func(key string) {
		run(false, func(bg context.Context, consented bool) (string, error) {
			resp, err := svcs.Config.Unset(bg, &configv1.UnsetRequest{Key: key, RequestId: rand.Text(), Consented: consented})
			if err != nil {
				return "", err
			}
			if !resp.GetFound() {
				fallback := key + " is not set"
				if dst := strings.TrimSpace(resp.GetDestination()); dst != "" {
					fallback = key + " is not set in " + dst
				}
				return cmp.Or(resp.GetNote(), fallback), nil
			}
			return cmp.Or(resp.GetNote(), "Removed "+key), nil
		})
	}
	lookupValue := func() {
		k := strings.TrimSpace(lookupKey)
		if k == "" || svcs == nil || svcs.Config == nil {
			return
		}
		updateData(func(d *environmentData) { d.LookupBusy, d.LookupKey, d.LookupRes, d.LookupErr = true, k, nil, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Config.Value(bg, &configv1.ValueRequest{Key: k})
			updateData(func(d *environmentData) {
				if d.LookupKey != k {
					return
				}
				d.LookupBusy = false
				if err != nil {
					d.LookupErr = rt.DescribeError(err).Message
					return
				}
				d.LookupRes = resp
			})
		}()
	}

	var headActs []element.Node
	if data.Busy && data.Loaded {
		headActs = append(headActs, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
	}
	headActs = append(headActs, kit.SecondaryBtn("env-check", "Check", style.ToneAuto, reload))
	var rows []element.Node
	if !p.Compact && !p.Embedded {
		rows = append(rows, kit.SectionHead(t, "Environment", "Settings files, saved keys, and variables", headActs...))
	} else if len(headActs) > 0 {
		rows = append(rows, component.Row(component.Props{Width: style.Full, JustifyContent: style.End, Gap: 1, FlexShrink: style.Off}, headActs...))
	}
	if !data.Loaded {
		return component.Col(component.Props{Width: style.Full, Gap: 1}, append(rows, kit.LoadingRow(t, "Checking settings..."))...)
	}

	openEdit := func(kind string) {
		if p.OnEdit != nil {
			p.OnEdit(kind)
			return
		}
		setRawEditKind(kind)
	}
	canEdit := p.OnEdit != nil || (svcs != nil && svcs.Config != nil)

	var fileRows []element.Node
	ownPath := data.Files.GetOwn()
	sharedPath := data.Files.GetShared()
	if ownPath != "" {
		lbl := "config.yaml"
		if sharedPath != "" && sharedPath != ownPath {
			lbl = "Profile config.yaml"
		}
		meta := ""
		if !data.Files.GetOwnExists() {
			meta = "Not created yet"
		}
		var editBtn element.Node
		if canEdit {
			editBtn = kit.SecondaryBtn("env-edit-yaml", "Edit", style.ToneAuto, func() { openEdit("yaml") })
		}
		fileRows = append(fileRows, kit.ListRow(t, lbl, meta, ownPath, editBtn))
	}
	if sharedPath != "" && sharedPath != ownPath {
		meta := "All profiles"
		if !data.Files.GetSharedExists() {
			meta += " · Not created yet"
		}
		btnID := "env-edit-shared"
		kind := "shared"
		if ownPath == "" {
			btnID = "env-edit-yaml"
			kind = "yaml"
		}
		var sharedBtn element.Node
		if canEdit {
			sharedBtn = kit.SecondaryBtn(btnID, "Edit", style.ToneAuto, func() { openEdit(kind) })
		}
		fileRows = append(fileRows, kit.ListRow(t, "Shared config.yaml", meta, sharedPath, sharedBtn))
	}
	if data.Files.GetRemote() != "" {
		fileRows = append(fileRows, kit.ListRow(t, "Remote config", "", data.Files.GetRemote()))
	}
	if env := data.Files.GetEnv(); env != "" {
		meta := ""
		if !data.Files.GetEnvExists() {
			meta = "Not created yet"
		}
		var envBtn element.Node
		if canEdit {
			envBtn = kit.SecondaryBtn("env-edit-env", "Edit", style.ToneAuto, func() { openEdit("env") })
		}
		fileRows = append(fileRows, kit.ListRow(t, ".env", meta, env, envBtn))
	}
	if backups := data.Files.GetBackups(); backups != "" {
		fileRows = append(fileRows, kit.ListRow(t, "Config backups", "", backups))
	}
	if install := data.Show.GetInstall(); install != "" {
		fileRows = append(fileRows, kit.ListRow(t, "Install folder", "", install))
	}
	hostSub := ""
	if h := strings.TrimSpace(data.Files.GetHost()); h != "" {
		hostSub = "Host: " + h
	}
	var filesAct element.Node
	if p.Compact {
		filesAct = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, headActs...)
	}
	if card := kit.GroupCard(t, "Files", hostSub, filesAct, fileRows...); card != nil {
		rows = append(rows, card)
	} else if p.Compact {
		rows = append(rows, component.Row(component.Props{Width: style.Full, JustifyContent: style.End, FlexShrink: style.Off}, headActs...))
	}

	var managedRows []element.Node
	if dir := data.Files.GetManagedDir(); dir != "" {
		managedRows = append(managedRows, kit.ListRow(t, "Managed folder", data.Files.GetManagedSystem(), dir))
	} else if sys := data.Files.GetManagedSystem(); sys != "" {
		managedRows = append(managedRows, kit.ListRow(t, "Managed by", "", sys))
	}
	if mkeys := data.Files.GetManagedKeys(); len(mkeys) > 0 {
		managedRows = append(managedRows, kit.ListRow(t, "Managed settings", kit.Plural(len(mkeys), "key", "keys"), strings.Join(mkeys, ", ")))
	}
	if menv := data.Files.GetManagedEnv(); len(menv) > 0 {
		managedRows = append(managedRows, kit.ListRow(t, "Managed variables", kit.Plural(len(menv), "variable", "variables"), strings.Join(menv, ", ")))
	}
	if card := kit.GroupCard(t, "Managed configuration", "", nil, managedRows...); card != nil {
		rows = append(rows, card)
	}

	if data.Check != nil {
		var problemRows []element.Node
		for _, line := range data.Check.GetDiagnostics() {
			problemRows = append(problemRows, kit.StatusRow(t.Warning, t.FG, line))
		}
		for _, key := range data.Check.GetStrays() {
			strayKey := key
			problemRows = append(problemRows, kit.ListRow(t, strayKey, "Unknown setting", "",
				kit.SecondaryBtn("env-stray-"+strayKey, "Remove", style.Danger, func() { setRemoving(strayKey) })))
		}
		if len(problemRows) == 0 {
			problemRows = append(problemRows, kit.StatusRow(t.Success, t.Success, "No problems found"))
		}
		rows = append(rows, kit.GroupCard(t, "Problems", "", nil, problemRows...))
	}

	var keyRows []element.Node
	var keysUnset []string
	for _, k := range data.Show.GetKeys() {
		if !k.GetSet() {
			keysUnset = append(keysUnset, k.GetLabel())
			continue
		}
		keyRows = append(keyRows, kit.ListRow(t, k.GetLabel(), "", "",
			component.Text(k.GetValue(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone})))
	}
	if len(keysUnset) > 0 {
		keyRows = append(keyRows, kit.ListRow(t, "Not set", "", strings.Join(keysUnset, ", ")))
	}
	if card := kit.GroupCard(t, "Keys", "", nil, keyRows...); card != nil {
		rows = append(rows, card)
	}

	var appsOn, appsOff []string
	for _, a := range data.Show.GetPlatforms() {
		if a.GetSet() {
			appsOn = append(appsOn, a.GetLabel())
		} else {
			appsOff = append(appsOff, a.GetLabel())
		}
	}
	var appRows []element.Node
	if len(appsOn) > 0 {
		appRows = append(appRows, kit.ListRow(t, "Set up", "", strings.Join(appsOn, ", ")))
	}
	if len(appsOff) > 0 {
		appRows = append(appRows, kit.ListRow(t, "Not set up", "", strings.Join(appsOff, ", ")))
	}
	if card := kit.GroupCard(t, "Chat apps", "", nil, appRows...); card != nil {
		rows = append(rows, card)
	}

	var skillRows []element.Node
	for _, s := range data.Show.GetSkills() {
		skillRows = append(skillRows, kit.ListRow(t, s.GetLabel(), s.GetOwner(), "",
			component.Text(cmp.Or(s.GetValue(), "Not set"), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone})))
	}
	if card := kit.GroupCard(t, "Skill values", "", nil, skillRows...); card != nil {
		rows = append(rows, card)
	}

	varRows := []element.Node{component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "env-filter", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					Value: state.Bind(filter, func(v string) {
						setFilter(v)
						setShowAllVars(false)
					}),
				},
				Placeholder: "Search variables...",
			},
			Prefix: "⌕ ",
		}),
		kit.PrimaryBtn("env-add", "+ Add", style.Primary, func() { openVar(nil) }),
	)}
	needle := strings.ToLower(strings.TrimSpace(filter))
	type envVarEntry struct {
		v        *configv1.Variable
		required bool
	}
	var candidates []envVarEntry
	missingReq := 0
	for _, each := range data.Check.GetRequired() {
		candidates = append(candidates, envVarEntry{v: each, required: true})
		if !each.GetSet() {
			missingReq++
		}
	}
	for _, each := range data.Check.GetOptional() {
		candidates = append(candidates, envVarEntry{v: each, required: false})
	}
	matches, setCount := 0, 0
	for _, entry := range candidates {
		v := entry.v
		if v.GetSet() {
			setCount++
		}
		// Always show unset required variables; only hide unset optional variables when search is empty and not showing all.
		if needle == "" && !v.GetSet() && !entry.required && !showAllVars {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(v.GetName()+" "+v.GetAbout()+" "+strings.Join(v.GetSettings(), " ")), needle) {
			continue
		}
		if matches++; !showAllVars && matches > envVarLimit {
			continue
		}
		label, meta := "Set", ""
		var acts []element.Node
		if v.GetSet() {
			label, meta = "Replace", "Set"
			if entry.required {
				meta = "Required · Set"
			}
			acts = append(acts, kit.SecondaryBtn("env-rm-"+v.GetName(), "Remove", style.Danger, func() { setRemoving(v.GetName()) }))
		} else if entry.required {
			meta = "Required · Missing"
		}
		btnTone := style.ToneAuto
		if entry.required && !v.GetSet() {
			btnTone = style.Warning
		}
		acts = append([]element.Node{kit.SecondaryBtn("env-set-"+v.GetName(), label, btnTone, func() { openVar(v) })}, acts...)
		varRows = append(varRows, kit.ListRow(t, v.GetName(), meta, cmp.Or(v.GetAbout(), strings.Join(v.GetSettings(), ", ")), acts...))
	}
	if !showAllVars && matches > envVarLimit {
		varRows = append(varRows, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
			component.Text(fmt.Sprintf("%d more not shown — refine filter", matches-envVarLimit), style.Style{FG: t.FGSecondary}),
			kit.SecondaryBtn("env-show-all", fmt.Sprintf("Show all (%d)", matches), style.ToneAuto, func() { setShowAllVars(true) }),
		))
	} else if matches == 0 {
		empty := "No variables set"
		if needle != "" {
			empty = "No matching variables"
		}
		var emptyRow element.Node = component.Text(empty, style.Style{FG: t.FGSecondary})
		if needle == "" && len(data.Check.GetOptional()) > 0 && !showAllVars {
			emptyRow = component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
				component.Text(empty, style.Style{FG: t.FGSecondary}),
				kit.SecondaryBtn("env-show-all", fmt.Sprintf("Show all (%d)", len(data.Check.GetOptional())), style.ToneAuto, func() { setShowAllVars(true) }),
			)
		}
		varRows = append(varRows, emptyRow)
	}
	varSub := fmt.Sprintf("%d set", setCount)
	if missingReq > 0 {
		varSub += fmt.Sprintf(" · %d missing required", missingReq)
	}
	rows = append(rows, kit.GroupCard(t, "Variables", varSub, nil, varRows...))

	lookupRows := []element.Node{
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "env-lookup-key", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						Value: state.Bind(lookupKey, setLookupKey),
					},
					Placeholder: "Setting key or ENV_VAR (e.g. agent.max_steps)",
					OnSubmit:    func(string) { lookupValue() },
				},
			}),
			setActionBtn("env-lookup-btn", "Inspect", false, style.ToneAuto, data.LookupBusy || strings.TrimSpace(lookupKey) == "", lookupValue),
		),
	}
	if data.LookupBusy {
		lookupRows = append(lookupRows, kit.LoadingRow(t, "Looking up "+data.LookupKey+"..."))
	} else if data.LookupErr != "" {
		lookupRows = append(lookupRows, kit.StatusRow(t.Danger, t.Danger, data.LookupErr))
	} else if res := data.LookupRes; res != nil {
		if !res.GetFound() {
			lookupRows = append(lookupRows, kit.StatusRow(t.FGSecondary, t.FGSecondary, data.LookupKey+" is not set."))
		} else {
			valTxt := strings.TrimSpace(cmp.Or(res.GetYaml(), res.GetJson()))
			lookupRows = append(lookupRows, kit.ListRow(t, data.LookupKey, "", cmp.Or(res.GetNote(), "Resolved value"),
				component.Text(valTxt, style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord}),
			))
		}
	}
	rows = append(rows, kit.GroupCard(t, "Inspect value", "Resolved setting or environment variable", nil, lookupRows...))

	switch {
	case data.Consent != "":
		rows = append(rows, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "env-consent",
			Title:        "Confirm change",
			Message:      data.Consent,
			ConfirmLabel: "Confirm",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { updateData(func(d *environmentData) { d.Consent, d.ConsentDo = "", nil }) },
			OnConfirm:    data.ConsentDo,
		}))
	case removing != "":
		key := removing
		rows = append(rows, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "env-rm-confirm",
			Title:        "Remove " + key + "?",
			Message:      "This removes " + key + " from this profile.",
			ConfirmLabel: "Remove",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setRemoving("") },
			OnConfirm: func() {
				setRemoving("")
				unset(key)
			},
		}))
	case varOpen:
		isSecret := varTarget.GetSecret() || setLooksSecretVar(varName)
		var mask rune
		if isSecret && !varReveal {
			mask = '•'
		}
		var body []element.Node
		if data.Err != "" {
			body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		title := "Set " + varTarget.GetName()
		if varTarget == nil {
			title = "Add variable"
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Name", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "env-var-name", Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(varName, setVarName),
						},
						Placeholder: "MY_VARIABLE",
					},
				}),
			))
		}
		// Keep the widget type stable across name edits and Show/Hide toggles so focus never drops mid-keystroke.
		var valInput element.Node
		if varTarget != nil && !varTarget.GetSecret() {
			valInput = component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:            "env-var-value",
					Value:         state.Bind(varValue, setVarValue),
					MinRows:       1,
					MaxRows:       6,
					SubmitOnEnter: true,
					AutoFocus:     true,
					InModal:       true,
					OnSubmit:      func(string) { saveVar() },
				}),
			)
		} else {
			valInput = component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "env-var-value", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, AutoFocus: varTarget != nil},
						Value: state.Bind(varValue, setVarValue),
					},
					OnSubmit: func(string) { saveVar() },
				},
				Mask: mask,
			})
		}
		var valRow element.Node = valInput
		if isSecret {
			revealLbl := "Show"
			if varReveal {
				revealLbl = "Hide"
			}
			valRow = component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End},
				valInput,
				kit.SecondaryBtn("env-var-reveal", revealLbl, style.ToneAuto, func() { setVarReveal(!varReveal) }),
			)
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text("Value", style.Style{FG: t.FGSecondary}),
			valRow,
		))
		if url := varTarget.GetSignupUrl(); url != "" {
			body = append(body, component.Text("Get a key: "+url, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		rows = append(rows, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "env-var-dialog",
			Title:    title,
			Subtitle: varTarget.GetAbout(),
			MaxWidth: 60,
			OnClose:  func() { setVarOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("env-var-cancel", "Cancel", style.ToneAuto, func() { setVarOpen(false) }),
				kit.PrimaryBtn("env-var-save", "Save", style.Primary, saveVar),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...)))
	case rawEditKind != "":
		rows = append(rows, RawFileDialog(RawFileDialogProps{
			Runtime: p.Runtime,
			Kind:    rawEditKind,
			Files:   data.Files,
			OnClose: func() { setRawEditKind("") },
			OnSaved: func() {
				reload()
				if p.OnChanged != nil {
					p.OnChanged()
				}
			},
			OnNotice: notice,
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})
