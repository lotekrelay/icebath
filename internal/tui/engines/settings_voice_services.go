package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type voiceKind struct {
	Kind  speechv1.Kind
	ID    string
	Title string
}

var voiceKinds = []voiceKind{
	{Kind: speechv1.Kind_KIND_VOICE, ID: "tts", Title: "Text to speech"},
	{Kind: speechv1.Kind_KIND_RECOGNIZER, ID: "stt", Title: "Speech to text"},
	{Kind: speechv1.Kind_KIND_TALKER, ID: "live", Title: "Live voice"},
}

// of returns the kind's services, the configured one, and the one Automatic resolves to.
func (k voiceKind) of(r *speechv1.ServicesReply) (services []*speechv1.Service, chosen, auto string) {
	switch k.Kind {
	case speechv1.Kind_KIND_VOICE:
		return r.GetVoices(), r.GetVoice(), r.GetSpeaking()
	case speechv1.Kind_KIND_RECOGNIZER:
		return r.GetRecognizers(), r.GetRecognizer(), r.GetAutomatic()
	}
	return r.GetTalkers(), r.GetTalker(), r.GetTalking()
}

type voiceServicesProps struct {
	Runtime    *rt.Runtime
	Snap       voiceSnapshot
	Kind       speechv1.Kind
	Open       func(voiceDialog)
	OnClose    func()
	OnChanged  func()
	OnInstall  func(title string, packages []string, engine string)
	OnNavigate func(nav.Route)
	OnNotice   func(string)
	OnSave     func(key string, val any)
}

// voiceServicesDialog lists the services of one kind with Use, their settings, install, and program actions.
var voiceServicesDialog = component.New(func(c *state.Ctx, p voiceServicesProps) element.Node {
	t := state.Use(c, app.Theme)
	keyEditSvc, setKeyEditSvc := state.UseState(c, "")
	keyEditVar, setKeyEditVar := state.UseState(c, "")
	keyEditVal, setKeyEditVal := state.UseState(c, "")
	keyEditReveal, setKeyEditReveal := state.UseState(c, false)
	kind := voiceKinds[0]
	for _, k := range voiceKinds {
		if k.Kind == p.Kind {
			kind = k
		}
	}
	services, chosen, auto := kind.of(p.Snap.Services)

	choose := func(name string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Speech == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Speech.Choose(bg, &speechv1.ChooseRequest{Kind: p.Kind, Service: name})
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			using := resp.GetService()
			if using == "" {
				using = "automatic"
			}
			p.OnNotice(kind.Title + ": " + using)
			p.OnChanged()
		}()
	}

	autoMeta := "none ready"
	for _, svc := range services {
		if svc.GetName() == auto {
			autoMeta = svc.GetTitle()
		}
	}
	autoDot := t.FGDisabled
	var autoRight []element.Node
	if chosen == "" {
		autoDot = t.Success
	} else {
		autoRight = append(autoRight, kit.SecondaryBtn("voice-use-auto", "Use", style.Primary, func() { choose("") }))
	}
	rows := []element.Node{kit.DotListRow(t, autoDot, "Automatic", autoMeta, "First available service", autoRight...)}

	openKeyEditor := func(svcName string, keys []string) {
		if len(keys) == 0 {
			return
		}
		setKeyEditSvc(svcName)
		setKeyEditVar(keys[0])
		setKeyEditVal("")
		setKeyEditReveal(false)
	}

	for _, s := range services {
		svc := s
		setup := svc.GetSetup()
		dot := t.FGDisabled
		if svc.GetName() == chosen {
			dot = t.Warning
		}
		if svc.GetInUse() {
			dot = t.Success
		}

		var opts []kit.SplitOption
		hasInstallOpt := false
		if line := svc.GetHindrance().GetInstall(); strings.HasPrefix(line, "/programs install ") {
			names := strings.Fields(strings.TrimPrefix(line, "/programs install "))
			opts = append(opts, kit.SplitOption{ID: "install", Label: "Install", Run: func() { p.OnInstall(svc.GetTitle(), names, "") }})
			hasInstallOpt = true
		} else if extra := setup.GetExtra(); extra != "" && !setup.GetInstalled() && setup.GetUnsupported() == "" {
			opts = append(opts, kit.SplitOption{ID: "install", Label: "Install", Run: func() { p.OnInstall(svc.GetTitle(), []string{extra}, "") }})
			hasInstallOpt = true
		}
		_ = hasInstallOpt
		if svc.GetHindrance().GetLack() == speechv1.Lack_LACK_SIGN_IN && p.OnNavigate != nil {
			signTarget := cmp.Or(setup.GetSignInProvider(), setup.GetSignIn(), "providers")
			signLabel := "Sign in"
			if prov := cmp.Or(setup.GetSignInProvider(), setup.GetSignIn()); prov != "" {
				signLabel = "Sign in (" + prov + ")"
			}
			opts = append(opts, kit.SplitOption{ID: "signin", Label: signLabel, Run: func() {
				p.OnClose()
				p.OnNavigate(nav.Route{View: nav.ViewModels, Section: "providers", Target: signTarget})
			}})
		}
		for _, ch := range svc.GetChoices() {
			choice := ch
			label := choice.GetTitle()
			if label == "" {
				label = choice.GetSetting()
			}
			opts = append(opts, kit.SplitOption{ID: choice.GetSetting(), Label: label, Run: func() {
				p.Open(voiceDialog{Name: "values", Kind: p.Kind, Service: svc, Choice: choice})
			}})
		}
		if len(setup.GetKeys()) > 0 && p.OnSave != nil {
			keys := setup.GetKeys()
			keyLbl := "Set API key"
			if len(setup.GetSet()) > 0 {
				keyLbl = "Update API key"
			}
			opts = append(opts, kit.SplitOption{ID: "apikey", Label: keyLbl, Run: func() {
				openKeyEditor(svc.GetName(), keys)
			}})
		}
		if svc.GetProgram() {
			opts = append(opts,
				kit.SplitOption{ID: "edit", Label: "Edit", Run: func() {
					p.Open(voiceDialog{Name: "program", Kind: p.Kind, Service: svc})
				}},
				kit.SplitOption{ID: "remove", Label: "Remove", DividerBefore: true, Danger: true, Run: func() {
					p.Open(voiceDialog{Name: "remove", Kind: p.Kind, Service: svc})
				}},
			)
		}
		hasSettingsOpt := false
		if section := svc.GetSection(); section != "" && !svc.GetProgram() && p.OnNavigate != nil {
			hasSettingsOpt = true
			opts = append(opts, kit.SplitOption{ID: "settings", Label: "Settings", Run: func() {
				p.OnClose()
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: section, Target: section})
			}})
		} else if extraSettings := svc.GetSettings(); len(extraSettings) > 0 && !svc.GetProgram() && p.OnNavigate != nil {
			hasSettingsOpt = true
			firstKey := extraSettings[0]
			opts = append(opts, kit.SplitOption{ID: "settings", Label: "Settings", Run: func() {
				p.OnClose()
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: firstKey})
			}})
		}

		var right []element.Node
		if svc.GetHindrance().GetLack() == speechv1.Lack_LACK_KEY && len(setup.GetKeys()) > 0 && p.OnSave != nil {
			keys := setup.GetKeys()
			right = append(right, kit.SecondaryBtn("voice-key-"+svc.GetName(), "Set key", style.ToneAuto, func() {
				openKeyEditor(svc.GetName(), keys)
			}))
		}
		btnID := "voice-use-" + svc.GetName()
		switch {
		case svc.GetName() != chosen:
			right = append(right, kit.SplitButton(kit.SplitButtonProps{
				ID: btnID, Label: "Use", Tone: style.Primary, Options: opts,
				OnDefault: func() { choose(svc.GetName()) },
			}))
		case len(opts) > 0:
			right = append(right, kit.SplitButton(kit.SplitButtonProps{
				ID: btnID, Label: opts[0].Label, OnDefault: opts[0].Run, Options: opts[1:],
			}))
		}

		stateLbl := voiceState(svc.GetState())
		metaParts := []string{stateLbl}
		if svc.GetName() == chosen && !svc.GetInUse() {
			metaParts = append(metaParts, "selected")
		}
		if svc.GetLocal() {
			metaParts = append(metaParts, "local")
		}
		if badge := setup.GetBadge(); badge != "" {
			metaParts = append(metaParts, badge)
		}
		meta := setVoiceDedupeMeta(metaParts...)

		var descParts []string
		switch {
		case svc.GetHindrance().GetLack() == speechv1.Lack_LACK_KEY && len(setup.GetKeys()) > 0:
			d := "Needs " + strings.Join(setup.GetKeys(), " or ")
			if link := setup.GetLink(); link != "" {
				d += " · " + link
			}
			descParts = append(descParts, d)
		case setup.GetUnsupported() != "":
			descParts = append(descParts, setup.GetUnsupported())
		case svc.GetHindrance().GetCause() != "":
			cause := svc.GetHindrance().GetCause()
			installLine := svc.GetHindrance().GetInstall()
			hasInstallHint := installLine != "" && !strings.HasPrefix(installLine, "/")
			if setVoiceRedundantCause(stateLbl, cause) && !hasInstallHint {
				if about := svc.GetAbout(); about != "" {
					descParts = append(descParts, about)
				}
			} else {
				d := cause
				if hasInstallHint {
					d += " · " + installLine
				}
				descParts = append(descParts, d)
			}
		case svc.GetAbout() != "":
			descParts = append(descParts, svc.GetAbout())
		}
		if absent := setup.GetAbsent(); len(absent) > 0 {
			var missing []string
			for _, pr := range absent {
				item := pr.GetName()
				if pr.GetInstall() != "" {
					item += " (" + pr.GetInstall() + ")"
				}
				missing = append(missing, item)
			}
			descParts = append(descParts, "Missing: "+strings.Join(missing, ", "))
		}
		if !hasSettingsOpt && !svc.GetProgram() && len(svc.GetSettings()) > 0 {
			descParts = append(descParts, "Settings: "+strings.Join(svc.GetSettings(), ", "))
		}
		rows = append(rows, kit.DotListRow(t, dot, svc.GetTitle(), meta, strings.Join(descParts, " · "), right...))

		if keyEditSvc == svc.GetName() && len(setup.GetKeys()) > 0 && p.OnSave != nil {
			keys := setup.GetKeys()
			curVar := keyEditVar
			if curVar == "" {
				curVar = keys[0]
			}
			saveKey := func() {
				v := strings.TrimSpace(keyEditVal)
				if v == "" {
					p.OnNotice("Enter an API key first")
					return
				}
				p.OnSave(curVar, v)
				setKeyEditSvc("")
				setKeyEditVal("")
			}
			mask := '•'
			revLbl := "Show"
			if keyEditReveal {
				mask = 0
				revLbl = "Hide"
			}
			var editorRows []element.Node
			if len(keys) > 1 {
				var keyOpts []component.Choice[string]
				for _, k := range keys {
					keyOpts = append(keyOpts, component.Choice[string]{Item: component.Item{Label: k}, Value: k})
				}
				editorRows = append(editorRows, component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "voice-key-var", Width: style.Full, Elevation: style.Flat},
						Value: state.Bind(curVar, setKeyEditVar),
					},
					Choices: component.Choices[string]{Options: keyOpts},
				}))
			} else {
				editorRows = append(editorRows, component.Text("API key ("+curVar+")", style.Style{FG: t.FGSecondary}))
			}
			editorRows = append(editorRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "voice-key-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(keyEditVal, setKeyEditVal),
						},
						Placeholder: "Paste API key...",
						OnSubmit:    func(string) { saveKey() },
					},
					Mask: mask,
				}),
				kit.SecondaryBtn("voice-key-reveal", revLbl, style.ToneAuto, func() { setKeyEditReveal(!keyEditReveal) }),
				kit.PrimaryBtn("voice-key-save", "Save", style.Primary, saveKey),
				kit.SecondaryBtn("voice-key-cancel", "Cancel", style.ToneAuto, func() { setKeyEditSvc("") }),
			))
			if link := setup.GetLink(); link != "" {
				editorRows = append(editorRows, component.Text("Get a key: "+link, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			rows = append(rows, kit.TintPanel(t, style.Primary, 2, 1, editorRows...))
		}
	}

	body := voiceInstallNodes(t, p.Snap)
	if p.Snap.Services == nil && !p.Snap.Loaded {
		body = append(body, kit.LoadingRow(t, "Loading speech services..."))
	} else {
		body = append(body, kit.GroupCard(t, "", "", nil, rows...))
	}

	actions := []element.Node{kit.SecondaryBtn("voice-services-done", "Close", style.ToneAuto, p.OnClose)}
	if p.Kind != speechv1.Kind_KIND_TALKER {
		actions = append(actions, kit.PrimaryBtn("voice-prog-add", "Add program", style.Primary, func() {
			p.Open(voiceDialog{Name: "program", Kind: p.Kind})
		}))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "voice-services-dialog",
		Title:    kind.Title,
		MaxWidth: 88,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// voiceInstallNodes renders the running install and the last install error.
func voiceInstallNodes(t style.Theme, snap voiceSnapshot) []element.Node {
	var out []element.Node
	if snap.Installing != "" {
		line := "Installing " + snap.Installing + "..."
		if snap.InstallStep != "" {
			line = snap.InstallStep
		}
		out = append(out, kit.LoadingRow(t, line))
	}
	if snap.InstallErr != "" {
		out = append(out, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.InstallErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	return out
}

type voiceValuesProps struct {
	Runtime *rt.Runtime
	Kind    speechv1.Kind
	Service *speechv1.Service
	Choice  *speechv1.Choice
	OnClose func()
	OnSave  func(string)
}

type voiceValuesState struct {
	Rev    uint64
	Loaded bool
	Values []*speechv1.Value
	Err    string
}

// voiceValuesDialog picks a value a speech service offers for one of its settings, such as its voice or model.
var voiceValuesDialog = component.New(func(c *state.Ctx, p voiceValuesProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(voiceValuesState{}))
	vals := state.Use(c, storeRef.Current)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Speech == nil {
			storeRef.Current.Set(voiceValuesState{Rev: 1, Loaded: true})
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 25*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Speech.Values(ctx, &speechv1.ValuesRequest{
				Kind:    p.Kind,
				Service: p.Service.GetName(),
				Setting: p.Choice.GetSetting(),
			})
			msg := resp.GetError()
			if err != nil {
				msg = rt.DescribeError(err).Message
			}
			storeRef.Current.Set(voiceValuesState{Rev: 1, Loaded: true, Values: resp.GetValues(), Err: msg})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Service.GetName(), p.Choice.GetSetting()))

	cur := p.Choice.GetValue()
	opts := []component.Choice[string]{{Item: component.Item{Label: "Default"}, Value: ""}}
	found := cur == ""
	for _, v := range vals.Values {
		if v.GetValue() == "" {
			opts[0].Label = v.GetTitle()
			opts[0].Description = v.GetAbout()
			continue
		}
		label := v.GetTitle()
		if label == "" {
			label = v.GetValue()
		}
		found = found || v.GetValue() == cur
		opts = append(opts, component.Choice[string]{
			Item:  component.Item{Label: label, Description: v.GetAbout(), Keywords: []string{v.GetValue()}},
			Value: v.GetValue(),
		})
	}
	if !found {
		opts = append(opts, component.Choice[string]{Item: component.Item{Label: cur}, Value: cur})
	}

	var body []element.Node
	if !vals.Loaded {
		body = append(body, kit.LoadingRow(t, "Loading values..."))
	} else {
		body = append(body, component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "voice-values-select", Width: style.Full, Elevation: style.Flat},
				Value: state.Bind(cur, p.OnSave),
			},
			Choices: component.Choices[string]{
				Options:  opts,
				Filter:   component.Filter{Show: true, Placeholder: "Search or type a value..."},
				OnCustom: func(q string) { p.OnSave(strings.TrimSpace(q)) },
			},
		}))
	}
	if vals.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(vals.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "voice-values-dialog",
		Title:    p.Service.GetTitle() + " · " + p.Choice.GetTitle(),
		Subtitle: p.Choice.GetAbout(),
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.SecondaryBtn("voice-values-back", "Back", style.ToneAuto, p.OnClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type voiceProgramProps struct {
	Runtime   *rt.Runtime
	Kind      speechv1.Kind
	Service   *speechv1.Service // nil adds a program
	OnClose   func()
	OnChanged func()
	OnNotice  func(string)
}

// voiceProgramDialog adds a speech program, or renames one and changes its fields.
var voiceProgramDialog = component.New(func(c *state.Ctx, p voiceProgramProps) element.Node {
	t := state.Use(c, app.Theme)
	muRef := state.UseRef(c, &sync.Mutex{})
	name, setName := state.UseState(c, p.Service.GetName())
	command, setCommand := state.UseState(c, "")
	editsRef := state.UseRef(c, state.NewStore(map[string]string{}))
	edits := state.Use(c, editsRef.Current)
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	adding := p.Service == nil

	fieldText := func(f *configv1.Setting) string {
		if v, ok := edits[f.GetKey()]; ok {
			return v
		}
		if text := icebath.ValueText(f.GetValue()); text != "" {
			return text
		}
		return strings.Join(icebath.ValueList(f.GetValue()), ", ")
	}
	setField := func(key, val string) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		next := make(map[string]string)
		for k, v := range editsRef.Current.Get() {
			next[k] = v
		}
		next[key] = val
		editsRef.Current.Set(next)
	}

	submit := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Speech == nil || busy {
			return
		}
		newName := strings.TrimSpace(name)
		if newName == "" {
			setErrMsg("Name is required.")
			return
		}
		setErrMsg("")
		setBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			if adding {
				resp, err := svcs.Speech.AddProgram(bg, &speechv1.AddProgramRequest{Kind: p.Kind, Name: newName, Command: strings.TrimSpace(command), RequestId: rand.Text()})
				setBusy(false)
				if err != nil {
					setErrMsg(rt.DescribeError(err).Message)
					return
				}
				p.OnNotice("Added " + resp.GetName())
				p.OnChanged()
				p.OnClose()
				return
			}
			saved := p.Service.GetName()
			change := func(req *speechv1.ChangeProgramRequest) bool {
				req.Kind, req.Name, req.RequestId = p.Kind, p.Service.GetName(), rand.Text()
				resp, err := svcs.Speech.ChangeProgram(bg, req)
				if err != nil {
					setBusy(false)
					setErrMsg(rt.DescribeError(err).Message)
					p.OnChanged()
					return false
				}
				saved = resp.GetName()
				return true
			}
			for _, f := range p.Service.GetFields() {
				text, ok := edits[f.GetKey()]
				if !ok {
					continue
				}
				value, err := voiceFieldValue(f, text)
				if err != nil {
					setBusy(false)
					setErrMsg(f.GetTitle() + ": " + err.Error())
					return
				}
				if !change(&speechv1.ChangeProgramRequest{Field: f.GetKey(), Value: value}) {
					return
				}
			}
			if newName != p.Service.GetName() && !change(&speechv1.ChangeProgramRequest{Rename: newName}) {
				return
			}
			setBusy(false)
			p.OnNotice("Saved " + saved)
			p.OnChanged()
			p.OnClose()
		}()
	}

	body := []element.Node{voiceField(t, "voice-prog-name", "Name", "my-program", name, setName, true, submit)}
	if adding {
		placeholder := "tool {input_path} {output_path}"
		if p.Kind == speechv1.Kind_KIND_RECOGNIZER {
			placeholder = "tool {input_path}"
		}
		body = append(body, kit.Hairline(t, 1), voiceAutoField(t, "voice-prog-command", "Command", placeholder, command, setCommand, 1, 5, false, submit))
	} else {
		for _, fld := range p.Service.GetFields() {
			f := fld
			id, cur := "voice-prog-"+f.GetKey(), fieldText(f)
			body = append(body, kit.Hairline(t, 1))
			switch {
			case f.GetKind() == configv1.Kind_KIND_TOGGLE:
				body = append(body, kit.SettingRow(t, f.GetTitle(), "", f.GetDescription(), component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: id},
						Value: state.Bind(cur == "true", func(on bool) {
							if on {
								setField(f.GetKey(), "true")
							} else {
								setField(f.GetKey(), "false")
							}
						}),
					},
				}), false))
			case len(f.GetOptions()) > 0:
				var opts []component.Choice[string]
				for _, o := range f.GetOptions() {
					opts = append(opts, component.Choice[string]{Item: component.Item{Label: o.GetTitle(), Description: o.GetDescription()}, Value: o.GetValue()})
				}
				colNodes := []element.Node{
					component.Text(f.GetTitle(), style.Style{FG: t.FGSecondary}),
					component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: id, Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(cur, func(next string) { setField(f.GetKey(), next) }),
						},
						Choices:     component.Choices[string]{Options: opts},
						Placeholder: f.GetShown(),
					}),
				}
				if f.GetDescription() != "" {
					colNodes = append(colNodes, component.Text(f.GetDescription(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, colNodes...))
			default:
				label := f.GetTitle()
				if f.GetUnit() != "" && f.GetKind() != configv1.Kind_KIND_DURATION {
					label += " (" + f.GetUnit() + ")"
				}
				placeholder := setVoiceFieldPlaceholder(f)
				var inputEl element.Node
				useArea := !f.GetSecret() && (f.GetKey() == "command" || f.GetKind() == configv1.Kind_KIND_LIST || (f.GetKind() == configv1.Kind_KIND_TEXT && f.GetKey() != "language" && f.GetKey() != "model"))
				if useArea {
					inputEl = kit.AutoTextArea(kit.AutoTextAreaProps{
						ID:            id,
						Value:         state.Bind(cur, func(next string) { setField(f.GetKey(), next) }),
						Placeholder:   placeholder,
						MinRows:       1,
						MaxRows:       5,
						SubmitOnEnter: true,
						InModal:       true,
						OnSubmit:      func(string) { submit() },
					})
				} else {
					mask := rune(0)
					if f.GetSecret() {
						mask = '•'
					}
					inputEl = component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat},
								Value: state.Bind(cur, func(next string) { setField(f.GetKey(), next) }),
							},
							Placeholder: placeholder,
							OnSubmit:    func(string) { submit() },
						},
						Mask: mask,
					})
				}
				colNodes := []element.Node{
					component.Text(label, style.Style{FG: t.FGSecondary}),
					inputEl,
				}
				if f.GetDescription() != "" {
					colNodes = append(colNodes, component.Text(f.GetDescription(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, colNodes...))
			}
		}
	}
	if busy {
		body = append(body, kit.LoadingRow(t, "Saving..."))
	}
	if errMsg != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	title, submitLbl := "Add speech-to-text program", "Add"
	if p.Kind == speechv1.Kind_KIND_VOICE {
		title = "Add text-to-speech program"
	}
	if !adding {
		title, submitLbl = "Edit "+p.Service.GetName(), "Save"
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "voice-prog-dialog",
		Title:    title,
		Subtitle: "Runs a shell command on the server",
		MaxWidth: 72,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("voice-prog-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("voice-prog-save", submitLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// voiceFieldValue encodes edited text as the YAML value ChangeProgram takes.
func voiceFieldValue(f *configv1.Setting, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "null", nil
	}
	switch f.GetKind() {
	case configv1.Kind_KIND_TOGGLE:
		if text == "true" || text == "false" {
			return text, nil
		}
		return "", fmt.Errorf("expected true or false")
	case configv1.Kind_KIND_NUMBER:
		if i, err := strconv.ParseInt(text, 10, 64); err == nil {
			return icebath.EncodeValue(i)
		}
		if fl, err := strconv.ParseFloat(text, 64); err == nil {
			return icebath.EncodeValue(fl)
		}
		return "", fmt.Errorf("expected a number")
	case configv1.Kind_KIND_DURATION:
		if i, err := strconv.ParseInt(text, 10, 64); err == nil {
			return icebath.EncodeValue(i)
		}
		if fl, err := strconv.ParseFloat(text, 64); err == nil {
			return icebath.EncodeValue(fl)
		}
		if d, err := time.ParseDuration(text); err == nil {
			secs := d.Seconds()
			if secs == float64(int64(secs)) {
				return icebath.EncodeValue(int64(secs))
			}
			return icebath.EncodeValue(secs)
		}
		return "", fmt.Errorf("expected a duration (for example 30s or 2m)")
	case configv1.Kind_KIND_LIST:
		var items []string
		for _, item := range strings.Split(text, ",") {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, item)
			}
		}
		return icebath.EncodeValue(items)
	}
	return icebath.EncodeValue(text)
}

// setVoiceDedupeMeta splits middot-separated fragments and removes case-insensitive duplicates while preserving order.
func setVoiceDedupeMeta(parts ...string) string {
	seen := make(map[string]bool, len(parts)+2)
	var out []string
	for _, p := range parts {
		for _, tok := range strings.Split(p, "·") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			key := strings.ToLower(tok)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, tok)
		}
	}
	return strings.Join(out, " · ")
}

// setVoiceRedundantCause reports whether a hindrance cause merely restates the row's state badge.
func setVoiceRedundantCause(stateLbl, cause string) bool {
	s := strings.ToLower(strings.Trim(strings.TrimSpace(stateLbl), "."))
	c := strings.ToLower(strings.Trim(strings.TrimSpace(cause), "."))
	if s == "" || c == "" {
		return false
	}
	return c == s || strings.Contains(c, s)
}

// setVoiceFieldPlaceholder returns an input-compatible placeholder (Go duration notation for KIND_DURATION).
func setVoiceFieldPlaceholder(f *configv1.Setting) string {
	if f == nil {
		return ""
	}
	if f.GetKind() != configv1.Kind_KIND_DURATION {
		return f.GetShown()
	}
	for _, raw := range []string{strings.TrimSpace(icebath.ValueText(f.GetValue())), strings.TrimSpace(icebath.ValueText(f.GetDefaultValue()))} {
		if raw == "" || raw == "null" || raw == "~" {
			continue
		}
		if secs, err := strconv.ParseInt(raw, 10, 64); err == nil && secs > 0 {
			if secs%60 == 0 {
				return fmt.Sprintf("%dm", secs/60)
			}
			return fmt.Sprintf("%ds", secs)
		}
		if _, err := time.ParseDuration(raw); err == nil {
			return raw
		}
	}
	shown := strings.TrimSpace(f.GetShown())
	fields := strings.Fields(strings.ToLower(shown))
	if len(fields) == 2 {
		if n, err := strconv.Atoi(fields[0]); err == nil && n > 0 {
			switch {
			case strings.HasPrefix(fields[1], "sec"):
				return fmt.Sprintf("%ds", n)
			case strings.HasPrefix(fields[1], "min"):
				return fmt.Sprintf("%dm", n)
			case strings.HasPrefix(fields[1], "hour"), strings.HasPrefix(fields[1], "hr"):
				return fmt.Sprintf("%dh", n)
			}
		}
	}
	return "30s"
}
