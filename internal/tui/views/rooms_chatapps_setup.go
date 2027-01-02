package views

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type chatAppSetupData struct {
	Rev      uint64
	Loaded   bool
	Busy     string
	Err      string
	Material *setupv1.MaterialResponse
	Missing  []*configv1.Setting
	Options  map[string]string // Edited bot options by key
	Values   map[string]string // Typed credentials by setting key
	Consent  string            // Consent text of a credential the server asks to confirm
}

type chatAppSetupProps struct {
	Runtime  *rt.Runtime
	App      *setupv1.ChatApp
	OnClose  func()
	OnNotice func(string)
}

// chatAppSetupDialog renders the guided setup of a chat app: vendor steps, bot files, commands and required settings.
var chatAppSetupDialog = component.New(func(c *state.Ctx, p chatAppSetupProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	storeRef := state.UseRef(c, state.NewStore(chatAppSetupData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	tab, setTab := state.UseState(c, "steps")
	homeDir, _ := os.UserHomeDir()
	saveDir, setSaveDir := state.UseState(c, homeDir)

	updateData := func(fn func(*chatAppSetupData)) {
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
	name := p.App.GetName()

	loadMaterial := func(options map[string]string, save bool) {
		if svcs == nil || svcs.ChatApps == nil || !p.App.GetMaterial() {
			updateData(func(d *chatAppSetupData) { d.Loaded = true })
			return
		}
		updateData(func(d *chatAppSetupData) { d.Busy = "material" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.ChatApps.Material(bg, &setupv1.MaterialRequest{App: name, Options: options, Save: save})
			updateData(func(d *chatAppSetupData) {
				d.Loaded = true
				d.Busy = ""
				d.Err = ""
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				} else {
					d.Material = resp
				}
			})
			if err == nil && save {
				notice("Saved setup files")
			}
		}()
	}

	// Steps can depend on the saved settings, so the material is read again when what is missing changes.
	state.UseEffect(c, func() state.Cleanup {
		loadMaterial(storeRef.Current.Get().Options, false)
		if svcs == nil || svcs.Config == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			var missing []*configv1.Setting
			for _, key := range p.App.GetMissingSettings() {
				resp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: key})
				if bg.Err() == context.Canceled {
					return
				}
				if err != nil {
					updateData(func(d *chatAppSetupData) { d.Err = rt.DescribeError(err).Message })
					continue
				}
				missing = append(missing, resp.GetSetting())
			}
			updateData(func(d *chatAppSetupData) { d.Missing = missing })
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, name, strings.Join(p.App.GetMissingSettings(), " "), p.App.GetMissing()))

	setValue := func(key, v string) {
		updateData(func(d *chatAppSetupData) {
			next := maps.Clone(d.Values)
			if next == nil {
				next = map[string]string{}
			}
			next[key] = v
			d.Values = next
		})
	}
	setOption := func(key, v string) {
		updateData(func(d *chatAppSetupData) {
			next := maps.Clone(d.Options)
			if next == nil {
				next = map[string]string{}
			}
			next[key] = v
			d.Options = next
		})
	}

	typed := false
	for _, v := range data.Values {
		if strings.TrimSpace(v) != "" {
			typed = true
		}
	}
	saveValues := func(consented bool) {
		if svcs == nil || svcs.Config == nil || data.Busy != "" || !typed {
			return
		}
		updateData(func(d *chatAppSetupData) { d.Busy, d.Err, d.Consent = "values", "", "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			var said []string
			for _, st := range data.Missing {
				key := st.GetKey()
				val := strings.TrimSpace(data.Values[key])
				if val == "" {
					continue
				}
				resp, err := svcs.Config.Put(bg, &configv1.PutRequest{Key: key, Value: val, Tag: st.GetInputTag(), Consented: consented})
				if err != nil {
					desc := rt.DescribeError(err)
					updateData(func(d *chatAppSetupData) {
						d.Busy = ""
						if desc.NeedsConsent {
							d.Consent = desc.Message
						} else {
							d.Err = desc.Message
						}
					})
					return
				}
				setValue(key, "")
				if note := cmp.Or(resp.GetWarning(), resp.GetNote()); note != "" {
					said = append(said, note)
				}
			}
			updateData(func(d *chatAppSetupData) { d.Busy = "" })
			notice(cmp.Or(strings.Join(said, " "), "Saved "+p.App.GetTitle()+" settings"))
		}()
	}

	turnOn := func() {
		if svcs == nil || svcs.Gateway == nil || data.Busy != "" {
			return
		}
		updateData(func(d *chatAppSetupData) { d.Busy, d.Err = "turn", "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			_, err := svcs.Gateway.Turn(bg, &gatewayv1.TurnRequest{App: name, On: true})
			updateData(func(d *chatAppSetupData) {
				d.Busy = ""
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				}
			})
			if err == nil {
				notice("Turned on " + p.App.GetTitle())
				p.OnClose()
			}
		}()
	}

	mat := data.Material
	tabs := []kit.SegmentOption{{ID: "gw-setup-tab-steps", Label: "Steps", Value: "steps"}}
	if len(mat.GetOptions()) > 0 {
		tabs = append(tabs, kit.SegmentOption{ID: "gw-setup-tab-options", Label: "Options", Value: "options"})
	}
	if len(mat.GetFiles()) > 0 {
		tabs = append(tabs, kit.SegmentOption{ID: "gw-setup-tab-files", Label: "Files", Value: "files"})
	}
	if len(mat.GetCommands()) > 0 || len(mat.GetLeftOut()) > 0 {
		tabs = append(tabs, kit.SegmentOption{ID: "gw-setup-tab-commands", Label: "Commands", Value: "commands"})
	}
	tabs = append(tabs, kit.SegmentOption{ID: "gw-setup-tab-settings", Label: "Required settings", Value: "settings"})
	active := tab
	if !p.App.GetMaterial() {
		active = "settings"
	}

	var body []element.Node
	var subHeader element.Node
	if p.App.GetMaterial() {
		subHeader = kit.SegmentedBar("gw-setup-tab", tabs, active, setTab)
	}
	if data.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	var actions []element.Node
	switch {
	case !data.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading setup..."))
	case active == "options":
		apply := func() {
			if data.Busy != "" {
				return
			}
			for _, o := range mat.GetOptions() {
				if least := int(o.GetLeast()); least > 0 {
					val, edited := data.Options[o.GetKey()]
					if !edited {
						val = o.GetValue()
					}
					if val != "" && len([]rune(val)) < least {
						updateData(func(d *chatAppSetupData) {
							d.Err = fmt.Sprintf("%s must be at least %s.", cmp.Or(o.GetTitle(), o.GetKey()), kit.Plural(least, "character", "characters"))
						})
						return
					}
				}
			}
			loadMaterial(data.Options, false)
		}
		lbl := "Apply"
		if data.Busy == "material" {
			lbl = "Applying..."
		}
		body = append(body, renderChatAppOptions(t, data, setOption, apply)...)
		actions = append(actions, kit.SecondaryBtn("gw-setup-apply", lbl, style.Primary, apply))
	case active == "files":
		hasBinary := false
		for _, f := range mat.GetFiles() {
			if len(f.GetData()) > 0 {
				hasBinary = true
				break
			}
		}
		if hasBinary {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Save folder on this computer", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "gw-setup-save-dir", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(saveDir, setSaveDir),
						},
						Placeholder: homeDir,
					},
				}),
			))
		}
		body = append(body, renderChatAppFiles(t, mat, func(f *setupv1.MaterialFile) {
			if curApp == nil {
				notice("Clipboard unavailable")
			} else if err := curApp.Clipboard().Write(f.GetText()); err != nil {
				notice("Copied in-app (terminal has no clipboard access)")
			} else {
				notice("Copied " + f.GetName())
			}
		}, func(f *setupv1.MaterialFile) {
			dir := expandRoomPath(saveDir)
			if dir == "" {
				dir = homeDir
			}
			base := filepath.Base(strings.TrimSpace(f.GetName()))
			if base == "" || base == "." || base == string(filepath.Separator) {
				base = "setup-file.bin"
			}
			dst := filepath.Join(dir, base)
			if err := os.WriteFile(dst, f.GetData(), 0o600); err != nil {
				notice(err.Error())
				return
			}
			notice("Saved " + dst)
		})...)
		actions = append(actions, kit.SecondaryBtn("gw-setup-save-files", "Save on server", style.ToneAuto, func() {
			if data.Busy == "" {
				loadMaterial(data.Options, true)
			}
		}))
	case active == "commands":
		body = append(body, renderChatAppCommands(t, mat)...)
	case active == "settings":
		body = append(body, renderChatAppRequired(t, p.App, data, setValue, func() { saveValues(false) })...)
	default:
		var steps []element.Node
		for i, step := range mat.GetSteps() {
			steps = append(steps, component.Row(component.Props{Width: style.Full, AlignItems: style.Start, Gap: 1, FlexShrink: style.Off},
				component.Text(fmt.Sprintf("%2d.", i+1), style.Style{FG: t.Primary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Text(step, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			))
		}
		body = append(body, steps...)
	}

	actions = append([]element.Node{kit.SecondaryBtn("gw-setup-close", "Close", style.ToneAuto, p.OnClose)}, actions...)
	if active == "settings" && len(data.Missing) > 0 {
		lbl := "Save"
		if data.Busy == "values" {
			lbl = "Saving..."
		}
		actions = append(actions, kit.PrimaryBtn("gw-setup-save", lbl, style.Primary, func() { saveValues(false) }))
	} else if !p.App.GetEnabled() && (p.App.GetReady() || p.App.GetLinks()) {
		actions = append(actions, kit.PrimaryBtn("gw-setup-turn-on", "Turn on", style.Primary, turnOn))
	}

	var nested element.Node
	if data.Consent != "" {
		nested = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "gw-setup-consent",
			Title:        "Save this setting?",
			Message:      data.Consent,
			ConfirmLabel: "Save",
			OnCancel:     func() { updateData(func(d *chatAppSetupData) { d.Consent = "" }) },
			OnConfirm:    func() { saveValues(true) },
		})
	}
	return element.Fragment(
		kit.ModalDialog(t, kit.ModalDialogProps{
			ID:        "gw-setup-dialog",
			Title:     "Set up " + p.App.GetTitle(),
			Subtitle:  p.App.GetAbout(),
			SubHeader: subHeader,
			MaxWidth:  84,
			OnClose:   p.OnClose,
			Actions:   actions,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...)),
		nested,
	)
})

func renderChatAppOptions(t style.Theme, data chatAppSetupData, setOption func(string, string), apply func()) []element.Node {
	var nodes []element.Node
	for _, o := range data.Material.GetOptions() {
		key := o.GetKey()
		val, edited := data.Options[key]
		if !edited {
			val = o.GetValue()
		}
		var control element.Node
		if len(o.GetChoices()) > 0 {
			var opts []component.Choice[string]
			for _, ch := range o.GetChoices() {
				opts = append(opts, component.Choice[string]{
					Item:  component.Item{Label: cmp.Or(ch.GetTitle(), ch.GetValue()), Description: ch.GetAbout()},
					Value: ch.GetValue(),
				})
			}
			control = component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "gw-setup-opt-" + key, Width: style.Full, Elevation: style.Flat},
					Value: state.Bind(val, func(v string) { setOption(key, v) }),
				},
				Choices: component.Choices[string]{Options: opts},
			})
		} else {
			control = component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "gw-setup-opt-" + key, Width: style.Full, Elevation: style.Flat},
						Value: state.Bind(val, func(v string) { setOption(key, v) }),
					},
					Placeholder: o.GetDefaultValue(),
					MaxLength:   int(o.GetMost()),
					OnSubmit:    func(string) { apply() },
				},
			})
		}
		nodes = append(nodes, chatAppField(t, o.GetTitle(), o.GetAbout(), control))
	}
	return nodes
}

func renderChatAppFiles(t style.Theme, mat *setupv1.MaterialResponse, copyFile, saveLocal func(*setupv1.MaterialFile)) []element.Node {
	var nodes []element.Node
	for i, fileEntry := range mat.GetFiles() {
		f := fileEntry
		about := f.GetAbout()
		if f.GetPath() != "" {
			about = "Saved to " + f.GetPath()
		}
		var right []element.Node
		if f.GetText() != "" {
			right = append(right, kit.SecondaryBtn(fmt.Sprintf("gw-setup-copy-%d", i), "Copy", style.ToneAuto, func() { copyFile(f) }))
		}
		if len(f.GetData()) > 0 && saveLocal != nil {
			right = append(right, kit.SecondaryBtn(fmt.Sprintf("gw-setup-save-local-%d", i), "Save file", style.ToneAuto, func() { saveLocal(f) }))
		}
		meta := ""
		if n := len(f.GetData()); n > 0 {
			meta = kit.FormatBytes(int64(n))
		}
		nodes = append(nodes, kit.ListRow(t, f.GetName(), meta, about, right...))
		if f.GetText() != "" {
			nodes = append(nodes, component.CodeBlock(component.CodeBlockProps{
				Props:    component.Props{Width: style.Full, MaxHeight: style.Cells(12), BG: kit.CodeEditorBG(t)},
				Code:     f.GetText(),
				Language: f.GetName(),
			}))
		}
	}
	return nodes
}

func renderChatAppCommands(t style.Theme, mat *setupv1.MaterialResponse) []element.Node {
	line := func(name, about string) element.Node {
		return component.Row(component.Props{Width: style.Full, AlignItems: style.Start, Gap: 2, FlexShrink: style.Off},
			component.Text("/"+name, style.Style{FG: t.FG, Width: style.Cells(20), TextWrap: style.WrapWord, FlexShrink: style.Off}),
			component.Text(about, style.Style{FG: t.FGSecondary, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
		)
	}
	var nodes []element.Node
	var rows []element.Node
	for _, cmd := range mat.GetCommands() {
		about := cmd.GetDescription()
		if usage := strings.TrimSpace(cmd.GetUsage()); usage != "" {
			about = strings.TrimSpace(about + "  " + usage)
		}
		rows = append(rows, line(cmd.GetName(), about))
	}
	nodes = append(nodes, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...))

	// Commands left out usually share one reason, so they are grouped by it.
	var reasons []string
	names := map[string][]string{}
	for _, left := range mat.GetLeftOut() {
		why := left.GetReason()
		if names[why] == nil {
			reasons = append(reasons, why)
		}
		names[why] = append(names[why], "/"+left.GetName())
	}
	if len(reasons) > 0 {
		nodes = append(nodes, kit.Hairline(t, 1))
	}
	for _, why := range reasons {
		nodes = append(nodes, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Omitted from command menu", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			component.Text(why, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			component.Text(strings.Join(names[why], ", "), style.Style{FG: t.FG, TextWrap: style.WrapWord}),
		))
	}
	return nodes
}

func renderChatAppRequired(t style.Theme, a *setupv1.ChatApp, data chatAppSetupData, setValue func(string, string), save func()) []element.Node {
	var nodes []element.Node
	if missing := strings.TrimSpace(a.GetMissing()); missing != "" {
		nodes = append(nodes, kit.StatusRow(t.Warning, t.FGSecondary, missing))
	} else {
		nodes = append(nodes, kit.StatusRow(t.Success, t.FGSecondary, "All required settings are filled in"))
	}
	switch a.GetConnection() {
	case "connected":
		nodes = append(nodes, kit.StatusRow(t.Success, t.FGSecondary, "Connected"))
	case "connecting":
		nodes = append(nodes, kit.StatusRow(t.Warning, t.FGSecondary, "Connecting..."))
	case "failed":
		nodes = append(nodes, kit.StatusRow(t.Danger, t.FGSecondary, cmp.Or(a.GetProblem(), "Connection failed")))
	}
	for i, st := range data.Missing {
		key := st.GetKey()
		val := data.Values[key]
		if lock := strings.TrimSpace(st.GetLocked()); lock != "" {
			nodes = append(nodes, kit.ListRow(t, st.GetTitle(), "locked", lock))
			continue
		}
		var control element.Node
		switch {
		case st.GetKind() == configv1.Kind_KIND_TOGGLE:
			control = component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "gw-setup-val-" + key},
					Value: state.Bind(val == "true", func(on bool) { setValue(key, fmt.Sprint(on)) }),
				},
			})
		case st.GetKind() == configv1.Kind_KIND_CHOICE && len(st.GetOptions()) > 0:
			var opts []component.Choice[string]
			for _, o := range st.GetOptions() {
				opts = append(opts, component.Choice[string]{
					Item:  component.Item{Label: cmp.Or(o.GetTitle(), o.GetValue()), Description: o.GetDescription()},
					Value: o.GetValue(),
				})
			}
			control = component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "gw-setup-val-" + key, Width: style.Full, Elevation: style.Flat},
					Value: state.Bind(val, func(v string) { setValue(key, v) }),
				},
				Choices:     component.Choices[string]{Options: opts},
				Placeholder: "Select...",
			})
		default:
			var mask rune
			if st.GetSecret() {
				mask = '•'
			}
			control = component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "gw-setup-val-" + key, Width: style.Full, Elevation: style.Flat, AutoFocus: i == 0},
						Value: state.Bind(val, func(v string) { setValue(key, v) }),
					},
					Placeholder: st.GetZero(),
					OnSubmit:    func(string) { save() },
				},
				Suffix: st.GetInputTag(),
				Mask:   mask,
			})
		}
		nodes = append(nodes, chatAppField(t, st.GetTitle(), st.GetDescription(), control))
	}
	return nodes
}

func chatAppField(t style.Theme, label, about string, control element.Node) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FG, Attrs: style.Bold}),
		kit.TextOrNil(about, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		control,
	)
}
