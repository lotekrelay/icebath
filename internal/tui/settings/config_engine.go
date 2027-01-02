package settings

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type configState struct {
	Loaded   bool
	Sections []*configv1.Section
	Settings []*configv1.Setting
	Mask     string
	RawFiles *configv1.FilesResponse
	Problems map[string]string

	// Consent modal
	ConsentKey    string
	ConsentWhy    string
	ConsentVal    any
	ConsentBeside map[string]string
	ConsentPut    bool
	ConsentPutVal string
	ConsentPutTag string
	ConsentUnset  bool

	// Reset confirm modal
	ResetKey    string
	ResetTitle  string
	ResetBeside map[string]string

	// Picker modal
	PickerKey      string
	PickerTitle    string
	PickerOpts     *configv1.OptionsResponse
	PickerSelected []string
	PickerSearch   bool
	PickerCustom   bool
	PickerOrdered  bool
	PickerEmpty    bool
	PickerZero     string
	PickerBeside   []string
	PickerNote     string

	// Table modal
	TableKey   string
	TableTitle string

	// Raw file editor modal (System / Config only)
	RawKind string
}

type configEngine struct {
	Data             configState
	Reload           func()
	Save             func(key string, val any, beside map[string]string, consented bool)
	Put              func(key, rawVal, tag string, consented bool)
	Unset            func(key string, consented bool)
	ValidateText     func(key, rawVal, tag string)
	EditValue        func(st *configv1.Setting) string
	SetEditValue     func(key, val string)
	OpenPicker       func(st *configv1.Setting)
	OpenTable        func(st *configv1.Setting)
	OpenRaw          func(kind string)
	RequestReset     func(st *configv1.Setting)
	RenderOverlays   func(t style.Theme) []element.Node
	RenderOwnedRows  func(t style.Theme, leaf Leaf, owned []*configv1.Setting, filterQuery, focusKey string, onNavigate func(nav.Route)) element.Node
}

func useConfigEngine(c *state.Ctx, r *rt.Runtime, shell rt.ShellSnapshot, onNotice func(string)) configEngine {
	storeRef := state.UseRef(c, state.NewStore(configState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	editMu := state.UseRef(c, &sync.Mutex{})
	editBufs := state.UseRef(c, map[string]string{})
	dirtyBufs := state.UseRef(c, map[string]bool{})
	editTickRef := state.UseRef(c, 0)
	_, setEditTick := state.UseState(c, 0)
	bumpEditTick := func() {
		editTickRef.Current++
		setEditTick(editTickRef.Current)
	}

	pickerFilter, setPickerFilter := state.UseState(c, "")
	pickerCustomVal, setPickerCustomVal := state.UseState(c, "")
	advExpanded, setAdvExpanded := state.UseState(c, map[string]bool{})

	updateData := func(fn func(*configState)) {
		muRef.Current.Lock()
		cp := storeRef.Current.Get()
		fn(&cp)
		storeRef.Current.Set(cp)
		muRef.Current.Unlock()
	}

	notify := func(msg string) {
		if strings.TrimSpace(msg) != "" && onNotice != nil {
			onNotice(msg)
		}
	}

	syncCleanBuffers := func(settings []*configv1.Setting) {
		editMu.Current.Lock()
		for _, st := range settings {
			if st == nil {
				continue
			}
			k := st.GetKey()
			if dirtyBufs.Current[k] {
				continue
			}
			editBufs.Current[k] = rawEditableValue(st)
		}
		editMu.Current.Unlock()
	}

	reload := func() {
		svcs := r.Services()
		if svcs == nil || svcs.Config == nil {
			updateData(func(d *configState) { d.Loaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Config.List(bg, &configv1.ListRequest{})
			rawFiles, _ := svcs.Config.Files(bg, &configv1.FilesRequest{})
			if err != nil {
				updateData(func(d *configState) { d.Loaded = true })
				return
			}
			settings := resp.GetSettings()
			syncCleanBuffers(settings)
			updateData(func(d *configState) {
				d.Loaded = true
				d.Sections = resp.GetSections()
				d.Settings = settings
				d.Mask = resp.GetMask()
				d.RawFiles = rawFiles
			})
		}()
	}

	// Patch <= 12 changed keys via targeted ConfigService.Get; fall back to debounced List for > 12 keys.
	patchKeys := func(changed []string) {
		if len(changed) == 0 {
			return
		}
		if len(changed) > 12 {
			reload()
			return
		}
		svcs := r.Services()
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 8*time.Second)
			defer cancel()
			fetched := make(map[string]*configv1.Setting, len(changed))
			for _, k := range changed {
				resp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: k})
				if err == nil && resp.GetSetting() != nil {
					fetched[strings.ToLower(k)] = resp.GetSetting()
				}
			}
			if len(fetched) == 0 {
				return
			}
			updateData(func(d *configState) {
				next := slices.Clone(d.Settings)
				for i, st := range next {
					if st == nil {
						continue
					}
					if updated, ok := fetched[strings.ToLower(st.GetKey())]; ok {
						next[i] = updated
						delete(fetched, strings.ToLower(st.GetKey()))
					}
				}
				d.Settings = next
			})
			cur := storeRef.Current.Get()
			syncCleanBuffers(cur.Settings)
			bumpEditTick()
		}()
	}

	// Initial load on profile/connection change.
	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(r, shell.Profile, shell.Connected))

	// Live targeted ConfigService.Watch stream across all loaded setting keys via SDK FollowSettings.
	loadedKeyCount := len(data.Settings)
	state.UseEffect(c, func() state.Cleanup {
		cli := r.Client()
		if cli == nil || loadedKeyCount == 0 {
			return nil
		}
		cur := storeRef.Current.Get()
		watchKeys := make([]string, 0, len(cur.Settings))
		seen := make(map[string]bool, len(cur.Settings))
		for _, st := range cur.Settings {
			if st == nil {
				continue
			}
			if k := strings.TrimSpace(st.GetKey()); k != "" && !seen[k] {
				seen[k] = true
				watchKeys = append(watchKeys, k)
			}
		}
		if len(watchKeys) == 0 {
			return nil
		}
		wCtx, cancel := context.WithCancel(r.Ctx())
		go func() {
			first := true
			_ = cli.FollowSettings(wCtx, shell.Profile, watchKeys, func(changes []icebath.Change) {
				if first {
					first = false
					return
				}
				keysChanged := make([]string, 0, len(changes))
				for _, ch := range changes {
					if k := strings.TrimSpace(ch.Key); k != "" {
						keysChanged = append(keysChanged, k)
					}
				}
				patchKeys(keysChanged)
			})
		}()
		return cancel
	}, state.On(r, shell.Profile, shell.Connected, loadedKeyCount))

	clearDirty := func(key string) {
		editMu.Current.Lock()
		delete(dirtyBufs.Current, key)
		editMu.Current.Unlock()
	}

	save := func(key string, val any, beside map[string]string, consented bool) {
		cli := r.Client()
		if cli == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
			defer cancel()
			vals := []icebath.SettingValue{{Key: key, Value: val}}
			for bk, bv := range beside {
				if bk == key {
					continue
				}
				if bv == "" || bv == icebath.ResetValue {
					vals = append(vals, icebath.SettingValue{Key: bk, Value: nil})
				} else {
					vals = append(vals, icebath.SettingValue{Key: bk, Value: icebath.Encoded(bv)})
				}
			}
			res, err := cli.SaveSettings(bg, icebath.SettingsSave{
				Values:    vals,
				Consented: consented,
			})
			if err != nil {
				desc := rt.DescribeError(err)
				if desc.NeedsConsent {
					updateData(func(d *configState) {
						d.ConsentKey = key
						d.ConsentVal = val
						d.ConsentBeside = beside
						d.ConsentPut = false
						d.ConsentUnset = false
						d.ConsentWhy = desc.Message
					})
					return
				}
				notify(desc.Message)
				return
			}
			clearDirty(key)
			updateData(func(d *configState) {
				if d.Problems != nil {
					next := maps.Clone(d.Problems)
					delete(next, key)
					for bk := range beside {
						delete(next, bk)
					}
					d.Problems = next
				}
			})
			msg := "Saved " + key
			if val == nil {
				msg = "Reset " + key + " to default"
			}
			if res != nil && res.Note != "" {
				msg = res.Note
			}
			notify(msg)
			reload()
			if isVoiceKey(key) {
				go r.RefreshVoice()
			}
		}()
	}

	put := func(key, rawVal, tag string, consented bool) {
		svcs := r.Services()
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Config.Put(bg, &configv1.PutRequest{
				Key:       key,
				Value:     rawVal,
				Tag:       tag,
				Consented: consented,
			})
			if err != nil {
				desc := rt.DescribeError(err)
				if desc.NeedsConsent {
					updateData(func(d *configState) {
						d.ConsentKey = key
						d.ConsentPut = true
						d.ConsentUnset = false
						d.ConsentPutVal = rawVal
						d.ConsentPutTag = tag
						d.ConsentBeside = nil
						d.ConsentWhy = desc.Message
					})
					return
				}
				updateData(func(d *configState) {
					next := maps.Clone(d.Problems)
					if next == nil {
						next = map[string]string{}
					}
					next[key] = desc.Message
					d.Problems = next
				})
				notify(desc.Message)
				return
			}
			clearDirty(key)
			updateData(func(d *configState) {
				if d.Problems != nil {
					next := maps.Clone(d.Problems)
					delete(next, key)
					d.Problems = next
				}
			})
			msg := "Saved " + key
			if resp != nil && resp.GetNote() != "" {
				msg = resp.GetNote()
			}
			notify(msg)
			reload()
			if isVoiceKey(key) {
				go r.RefreshVoice()
			}
		}()
	}

	unset := func(key string, consented bool) {
		svcs := r.Services()
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Config.Unset(bg, &configv1.UnsetRequest{
				Key:       key,
				RequestId: rand.Text(),
				Consented: consented,
			})
			if err != nil {
				desc := rt.DescribeError(err)
				if desc.NeedsConsent {
					updateData(func(d *configState) {
						d.ConsentKey = key
						d.ConsentPut = false
						d.ConsentUnset = true
						d.ConsentBeside = nil
						d.ConsentWhy = desc.Message
					})
					return
				}
				notify(desc.Message)
				return
			}
			clearDirty(key)
			msg := "Cleared " + key
			if resp != nil && resp.GetNote() != "" {
				msg = resp.GetNote()
			}
			notify(msg)
			reload()
			if isVoiceKey(key) {
				go r.RefreshVoice()
			}
		}()
	}

	validateText := func(key, rawVal, tag string) {
		svcs := r.Services()
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 4*time.Second)
			defer cancel()
			resp, err := svcs.Config.Validate(bg, &configv1.ValidateRequest{
				Key:   key,
				Input: &configv1.ValidateRequest_Text{Text: rawVal},
				Tag:   tag,
			})
			if err != nil {
				return
			}
			updateData(func(d *configState) {
				next := maps.Clone(d.Problems)
				if next == nil {
					next = map[string]string{}
				}
				if p := strings.TrimSpace(resp.GetProblem()); p != "" && resp.GetRefusal() != "config_consent" {
					next[key] = p
				} else {
					delete(next, key)
				}
				d.Problems = next
			})
		}()
	}

	openPicker := func(st *configv1.Setting) {
		if st == nil {
			return
		}
		title := cmp.Or(st.GetTitle(), st.GetKey())
		setPickerFilter("")
		setPickerCustomVal("")

		// Plain static list with no dynamic picker.
		if st.GetPicks() == "" && st.GetPicker() == nil && st.GetKind() == configv1.Kind_KIND_LIST {
			opts := st.GetOptions()
			selected := icebath.ValueList(st.GetValue())
			allowCustom := len(opts) == 0
			updateData(func(d *configState) {
				d.PickerKey = st.GetKey()
				d.PickerTitle = title
				d.PickerSearch = len(opts) > 8
				d.PickerCustom = allowCustom
				d.PickerOpts = &configv1.OptionsResponse{Options: opts, Multi: true, AllowCustom: allowCustom}
				d.PickerSelected = selected
				d.PickerOrdered = st.GetOrdered() || len(opts) == 0
				d.PickerEmpty = st.GetEmpty()
				d.PickerZero = st.GetZero()
				d.PickerBeside = nil
				d.PickerNote = ""
			})
			return
		}

		// Client-preferred local audio devices when dialed into a remote server (PICKER_LOCALITY_CLIENT_PREFERRED).
		pk := st.GetPicker()
		if pk != nil && pk.GetLocality() == configv1.PickerLocality_PICKER_LOCALITY_CLIENT_PREFERRED && !shell.Local {
			kind := strings.ToLower(strings.TrimSpace(pk.GetKind()))
			if kind == "microphone" || kind == "speaker" {
				go func() {
					var devs []icebath.AudioDevice
					if kind == "microphone" {
						devs, _ = icebath.Microphones()
					} else {
						devs, _ = icebath.Speakers()
					}
					opts := make([]*configv1.Option, 0, len(devs)+1)
					opts = append(opts, &configv1.Option{Value: "", Title: cmp.Or(st.GetZero(), "System default"), Description: "Use this computer's default audio device"})
					cur := strings.TrimSpace(rawEditableValue(st))
					for _, dev := range devs {
						val := cmp.Or(dev.Value, dev.Name)
						title := cmp.Or(dev.Name, val)
						desc := dev.Host
						if dev.Default {
							desc = cmp.Or(desc+" · System default", "System default")
						}
						opts = append(opts, &configv1.Option{
							Value:       val,
							Title:       title,
							Description: desc,
							Current:     val == cur || dev.Name == cur,
						})
					}
					updateData(func(d *configState) {
						d.PickerKey = st.GetKey()
						d.PickerTitle = title
						d.PickerSearch = len(opts) > 8
						d.PickerCustom = true
						d.PickerOpts = &configv1.OptionsResponse{Options: opts, AllowCustom: true, Locality: pk.GetLocality()}
						d.PickerSelected = nil
						d.PickerOrdered = false
						d.PickerEmpty = st.GetEmpty()
						d.PickerZero = st.GetZero()
						d.PickerBeside = slices.Clone(pk.GetBeside())
						d.PickerNote = "Showing local audio devices on this computer."
					})
				}()
				return
			}
		}

		svcs := r.Services()
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Config.Options(bg, &configv1.OptionsRequest{Key: st.GetKey()})
			if err != nil {
				notify(rt.DescribeError(err).Message)
				return
			}
			var searchable, allowCustom bool
			var beside []string
			note := resp.GetNote()
			if pk != nil {
				searchable = pk.GetSearchable()
				allowCustom = pk.GetAllowCustom()
				beside = slices.Clone(pk.GetBeside())
				if pk.GetLocality() == configv1.PickerLocality_PICKER_LOCALITY_CLIENT_PREFERRED && !shell.Local && note == "" {
					note = "Showing server host choices; custom values are accepted."
					allowCustom = true
				}
			}
			allowCustom = allowCustom || resp.GetAllowCustom()
			var selected []string
			if resp.GetMulti() {
				selected = icebath.ValueList(st.GetValue())
			}
			updateData(func(d *configState) {
				d.PickerKey = st.GetKey()
				d.PickerTitle = title
				d.PickerSearch = searchable || len(resp.GetOptions()) > 8
				d.PickerCustom = allowCustom
				d.PickerOpts = resp
				d.PickerSelected = selected
				d.PickerOrdered = resp.GetMulti() && st.GetOrdered()
				d.PickerEmpty = st.GetEmpty()
				d.PickerZero = st.GetZero()
				d.PickerBeside = beside
				d.PickerNote = note
			})
		}()
	}

	openTable := func(st *configv1.Setting) {
		if st == nil {
			return
		}
		updateData(func(d *configState) {
			d.TableKey = st.GetKey()
			d.TableTitle = cmp.Or(st.GetTitle(), st.GetKey())
		})
	}

	openRaw := func(kind string) {
		updateData(func(d *configState) { d.RawKind = kind })
	}

	requestReset := func(st *configv1.Setting) {
		if st == nil {
			return
		}
		besideReset := besideResetMap(st.GetPicker().GetBeside())
		if st.GetSecret() {
			unset(st.GetKey(), false)
			return
		}
		if st.GetConsent() != "" || len(besideReset) > 0 {
			updateData(func(d *configState) {
				d.ResetKey = st.GetKey()
				d.ResetTitle = cmp.Or(st.GetTitle(), st.GetKey())
				d.ResetBeside = besideReset
			})
			return
		}
		save(st.GetKey(), nil, besideReset, false)
	}

	editValue := func(st *configv1.Setting) string {
		editMu.Current.Lock()
		defer editMu.Current.Unlock()
		if v, ok := editBufs.Current[st.GetKey()]; ok {
			return v
		}
		return rawEditableValue(st)
	}

	setEditValue := func(key, val string) {
		editMu.Current.Lock()
		editBufs.Current[key] = val
		dirtyBufs.Current[key] = true
		editMu.Current.Unlock()
		bumpEditTick()
	}

	renderSettingRow := func(t style.Theme, leaf Leaf, st *configv1.Setting, focusKey string, onNavigate func(nav.Route)) element.Node {
		if st == nil {
			return nil
		}
		key := st.GetKey()
		title := cmp.Or(strings.TrimSpace(st.GetTitle()), key)
		desc := strings.TrimSpace(st.GetDescription())
		locked := strings.TrimSpace(st.GetLocked())
		focused := focusKey != "" && strings.EqualFold(focusKey, key)

		// Custom settings: hide ManagedKeys owned inline; link others to their managing surface.
		if st.GetCustom() {
			if slices.ContainsFunc(leaf.ManagedKeys, func(mk string) bool {
				return strings.EqualFold(mk, key) || strings.HasPrefix(strings.ToLower(key), strings.ToLower(mk)+".")
			}) {
				return nil
			}
			var linkBtn element.Node
			if dom := st.GetDomain(); dom != nil && dom.GetDomain() != "" && onNavigate != nil {
				dest := nav.ResolveOpenView(dom.GetDomain(), "")
				if dest.EffectiveView() != nav.ViewSettings || dest.Category != leaf.Category || dest.EffectiveLeaf() != leaf.ID {
					linkBtn = kit.PlainBtn("cfg-owner-"+key, cmp.Or(dom.GetLabel(), "Open")+" →", t.Primary, false, func() {
						onNavigate(dest)
					})
				}
			}
			if linkBtn == nil {
				return nil
			}
			return component.ItemRow(component.ItemRowProps{
				Props: component.Props{ID: "cfg-row-" + key, Width: style.Full, FlexShrink: style.Off},
				Item:  component.Item{Label: title, Description: desc},
				Trailing: linkBtn,
			})
		}

		badge := ""
		switch st.GetSource() {
		case configv1.Source_SOURCE_ENVIRONMENT:
			if v := st.GetVariable(); v != "" {
				badge = "env:" + v
			} else {
				badge = "env"
			}
		case configv1.Source_SOURCE_MANAGED:
			badge = "managed"
		default:
			if st.GetChanged() {
				badge = "modified"
			}
		}

		var metaLines []string
		if desc != "" {
			metaLines = append(metaLines, desc)
		}
		if prob := data.Problems[key]; prob != "" {
			metaLines = append(metaLines, "Error: "+prob)
		} else if locked != "" {
			metaLines = append(metaLines, "Locked: "+locked)
		} else if st.GetInvalid() {
			metaLines = append(metaLines, "Current value invalid; using default.")
		}
		rowDesc := strings.Join(metaLines, " · ")

		var resetBtn element.Node
		if st.GetChanged() && locked == "" {
			resetBtn = kit.PlainBtn("cfg-reset-"+key, "Reset", t.FGSecondary, false, func() {
				requestReset(st)
			})
		}

		var control element.Node
		switch {
		case locked != "":
			control = component.Text(cmp.Or(st.GetShown(), "Locked"), style.Style{FG: t.FGDisabled, TextWrap: style.WrapTruncate})

		case st.GetKind() == configv1.Kind_KIND_TOGGLE:
			curBool := strings.EqualFold(strings.TrimSpace(st.GetValue()), "true")
			control = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "cfg-sw-" + key, Label: title},
						Value: state.Bind(curBool, func(next bool) {
							save(key, next, nil, false)
						}),
					},
				}),
				resetBtn,
			)

		case isTableSetting(st):
			summary := cmp.Or(st.GetShown(), "Manage entries")
			control = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Text(summary, style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate, MaxWidth: style.Cells(24)}),
				kit.SecondaryBtn("cfg-tbl-"+key, "Manage", style.ToneAuto, func() { openTable(st) }),
				resetBtn,
			)

		case st.GetPicks() != "" || st.GetPicker() != nil || (st.GetKind() == configv1.Kind_KIND_LIST && len(st.GetOptions()) > 0):
			summary := cmp.Or(st.GetShown(), st.GetZero(), "Not set")
			control = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Text(summary, style.Style{FG: t.FGHighlight, TextWrap: style.WrapTruncate, MaxWidth: style.Cells(28)}),
				kit.SecondaryBtn("cfg-pick-"+key, "Choose", style.ToneAuto, func() { openPicker(st) }),
				resetBtn,
			)

		case st.GetKind() == configv1.Kind_KIND_CHOICE && len(st.GetOptions()) > 0:
			opts := make([]component.Choice[string], 0, len(st.GetOptions()))
			curVal := strings.TrimSpace(rawEditableValue(st))
			for _, o := range st.GetOptions() {
				opts = append(opts, component.Choice[string]{
					Item:  component.Item{Label: cmp.Or(o.GetTitle(), o.GetValue()), Description: o.GetDescription(), Badge: o.GetBadge()},
					Value: o.GetValue(),
				})
				if o.GetCurrent() && curVal == "" {
					curVal = o.GetValue()
				}
			}
			control = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "cfg-sel-" + key, MinWidth: style.Cells(18)},
						Value: state.Bind(curVal, func(next string) {
							save(key, next, nil, false)
						}),
					},
					Choices: component.Choices[string]{Options: opts},
				}),
				resetBtn,
			)

		default:
			val := editValue(st)
			tag := st.GetInputTag()
			placeholder := cmp.Or(st.GetZero(), st.GetDefaultShown(), "Enter value...")
			if st.GetSecret() && st.GetValue() != "" {
				placeholder = cmp.Or(data.Mask, "••••••••") + " (unchanged)"
			}
			commit := func(v string) {
				if st.GetSecret() && strings.TrimSpace(v) == "" {
					return
				}
				put(key, v, tag, false)
			}
			inputEl := component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:    "cfg-in-" + key,
							Width: style.Cells(26),
						},
						Value: state.Bind(val, func(next string) {
							setEditValue(key, next)
							validateText(key, next, tag)
						}),
					},
					Placeholder: placeholder,
					OnSubmit:    commit,
				},
				Mask: func() rune {
					if st.GetSecret() && !strings.HasPrefix(strings.TrimSpace(val), "${") {
						return '•'
					}
					return 0
				}(),
			})
			var tagNode element.Node
			if tag != "" {
				tagNode = component.Text(tag, style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off})
			}
			control = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				inputEl,
				tagNode,
				kit.SecondaryBtn("cfg-save-"+key, "Save", style.ToneAuto, func() { commit(editValue(st)) }),
				resetBtn,
			)
		}

		rowProps := component.Props{
			ID:         "cfg-row-" + key,
			Width:      style.Full,
			FlexShrink: style.Off,
		}
		if focused {
			rowProps.BG = style.Mix(t.BG, t.Primary, 0.14)
			rowProps.Padding = style.XY(1, 0)
		}
		return component.ItemRow(component.ItemRowProps{
			Props: rowProps,
			Item: component.Item{
				Label:       title,
				Description: rowDesc,
				Badge:       badge,
			},
			Trailing:   control,
			StackBelow: 68,
		})
	}

	renderOwnedRows := func(t style.Theme, leaf Leaf, owned []*configv1.Setting, filterQuery, focusKey string, onNavigate func(nav.Route)) element.Node {
		if len(owned) == 0 {
			return nil
		}
		fq := strings.ToLower(strings.TrimSpace(filterQuery))
		var standardNodes, advancedNodes []element.Node
		focusInAdvanced := false

		for _, st := range owned {
			if st == nil {
				continue
			}
			if fq != "" {
				hay := strings.ToLower(st.GetKey() + " " + st.GetTitle() + " " + st.GetDescription() + " " + st.GetShown())
				if !strings.Contains(hay, fq) {
					continue
				}
			}
			node := renderSettingRow(t, leaf, st, focusKey, onNavigate)
			if node == nil {
				continue
			}
			if st.GetAdvanced() {
				if focusKey != "" && strings.EqualFold(focusKey, st.GetKey()) {
					focusInAdvanced = true
				}
				advancedNodes = append(advancedNodes, node)
			} else {
				standardNodes = append(standardNodes, node)
			}
		}

		if len(standardNodes) == 0 && len(advancedNodes) == 0 {
			return nil
		}

		var parts []element.Node
		if len(standardNodes) > 0 {
			parts = append(parts, kit.GroupCard(t, "Settings", "", nil, standardNodes...))
		}
		if len(advancedNodes) > 0 {
			accID := "adv-" + leaf.Key()
			isOpen := advExpanded[accID] || fq != "" || focusInAdvanced
			var expanded []string
			if isOpen {
				expanded = []string{accID}
			}
			parts = append(parts, component.Accordion(component.AccordionProps{
				Props: component.Props{
					ID:         "cfg-adv-accordion-" + leaf.ID,
					Width:      style.Full,
					FlexShrink: style.Off,
				},
				Expanded: state.Bind(expanded, func(next []string) {
					cp := maps.Clone(advExpanded)
					if cp == nil {
						cp = map[string]bool{}
					}
					cp[accID] = slices.Contains(next, accID)
					setAdvExpanded(cp)
				}),
				Panels: []component.Panel{
					{
						Item: component.Item{
							ID:    accID,
							Label: fmt.Sprintf("Advanced (%d)", len(advancedNodes)),
						},
						Content: component.Col(component.Props{Width: style.Full, Gap: 1, Padding: style.Edges{Top: 1}}, advancedNodes...),
					},
				},
			}))
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, parts...)
	}

	renderOverlays := func(t style.Theme) []element.Node {
		var overlays []element.Node

		// 1. Consent confirmation dialog (config_consent)
		if data.ConsentKey != "" {
			ck := data.ConsentKey
			cVal := data.ConsentVal
			cBeside := data.ConsentBeside
			cPut := data.ConsentPut
			cPutVal := data.ConsentPutVal
			cPutTag := data.ConsentPutTag
			cUnset := data.ConsentUnset
			clearConsent := func() {
				updateData(func(d *configState) {
					d.ConsentKey = ""
					d.ConsentWhy = ""
					d.ConsentBeside = nil
				})
			}
			overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
				ID:           "cfg-consent-dialog",
				Title:        "Confirm protection change",
				Message:      cmp.Or(data.ConsentWhy, "This change lowers a safety protection for "+ck+"."),
				ConfirmLabel: "Apply change",
				CancelLabel:  "Cancel",
				ConfirmTone:  style.Warning,
				OnCancel:     clearConsent,
				OnConfirm: func() {
					clearConsent()
					switch {
					case cUnset:
						unset(ck, true)
					case cPut:
						put(ck, cPutVal, cPutTag, true)
					default:
						save(ck, cVal, cBeside, true)
					}
				},
			}))
		}

		// 2. Reset confirm dialog
		if data.ResetKey != "" {
			rk := data.ResetKey
			rBeside := data.ResetBeside
			clearReset := func() {
				updateData(func(d *configState) {
					d.ResetKey = ""
					d.ResetTitle = ""
					d.ResetBeside = nil
				})
			}
			overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
				ID:           "cfg-reset-dialog",
				Title:        "Reset " + data.ResetTitle + "?",
				Message:      "Restores this setting and any paired settings to their default values.",
				ConfirmLabel: "Reset",
				CancelLabel:  "Cancel",
				ConfirmTone:  style.Warning,
				OnCancel:     clearReset,
				OnConfirm: func() {
					clearReset()
					save(rk, nil, rBeside, false)
				},
			}))
		}

		// 3. Unified Picker dialog (single, multi, beside/Option.sets, client-preferred local devices)
		if data.PickerKey != "" && data.PickerOpts != nil {
			pkKey := data.PickerKey
			opts := data.PickerOpts.GetOptions()
			isMulti := data.PickerOpts.GetMulti()
			closePicker := func() {
				updateData(func(d *configState) {
					d.PickerKey = ""
					d.PickerOpts = nil
				})
			}
			pf := strings.ToLower(strings.TrimSpace(pickerFilter))
			var bodyNodes []element.Node
			if data.PickerNote != "" {
				bodyNodes = append(bodyNodes, component.Text(data.PickerNote, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			if data.PickerSearch {
				bodyNodes = append(bodyNodes, component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "cfg-picker-filter", Width: style.Full, AutoFocus: true},
							Value: state.Bind(pickerFilter, setPickerFilter),
						},
						Placeholder: "Filter choices...",
					},
					Prefix: component.IconSearch.Glyph(),
				}))
			}
			var optRows []element.Node
			for idx, o := range opts {
				opt := o
				lbl := cmp.Or(opt.GetTitle(), opt.GetValue(), data.PickerZero, "Default")
				if pf != "" && !strings.Contains(strings.ToLower(lbl+" "+opt.GetValue()+" "+opt.GetDescription()+" "+opt.GetGroup()), pf) {
					continue
				}
				selected := opt.GetCurrent()
				if isMulti {
					selected = slices.Contains(data.PickerSelected, opt.GetValue())
				}
				mark := "  "
				fg := t.FG
				if selected {
					mark = "✓ "
					fg = t.Primary
				}
				optRows = append(optRows, component.Row(component.Props{
					ID:             fmt.Sprintf("cfg-picker-opt-%d", idx),
					Label:          lbl,
					Role:           "option",
					Width:          style.Full,
					Padding:        style.XY(1, 0),
					JustifyContent: style.SpaceBetween,
					AlignItems:     style.Center,
					MouseShape:     style.MouseShapePointer,
					FG:             fg,
					When: style.When{
						style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, BG: style.Mix(t.BG, t.Primary, 0.14)}},
					},
					OnClick: func(*event.MouseEvent) {
						if opt.GetUnavailable() {
							return
						}
						if isMulti {
							cur := slices.Clone(data.PickerSelected)
							if slices.Contains(cur, opt.GetValue()) {
								cur = slices.DeleteFunc(cur, func(v string) bool { return v == opt.GetValue() })
							} else {
								cur = append(cur, opt.GetValue())
							}
							updateData(func(d *configState) { d.PickerSelected = cur })
							return
						}
						closePicker()
						save(pkKey, opt.GetValue(), opt.GetSets(), false)
					},
				},
					component.Text(mark+lbl, style.Style{TextWrap: style.WrapTruncate}),
					kit.TextOrNil(opt.GetBadge(), style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off}),
				))
			}
			if isMulti && len(data.PickerSelected) > 0 {
				var selRows []element.Node
				for i, sv := range data.PickerSelected {
					idx := i
					val := sv
					var rowBtns []element.Node
					if data.PickerOrdered && idx > 0 {
						rowBtns = append(rowBtns, kit.SecondaryBtn(fmt.Sprintf("cfg-pick-up-%d", idx), "↑", style.ToneAuto, func() {
							cur := slices.Clone(data.PickerSelected)
							if idx > 0 && idx < len(cur) {
								cur[idx-1], cur[idx] = cur[idx], cur[idx-1]
								updateData(func(d *configState) { d.PickerSelected = cur })
							}
						}))
					}
					rowBtns = append(rowBtns, kit.SecondaryBtn(fmt.Sprintf("cfg-pick-rm-%d", idx), "×", style.Danger, func() {
						cur := slices.Clone(data.PickerSelected)
						if idx >= 0 && idx < len(cur) {
							cur = slices.Delete(cur, idx, idx+1)
							updateData(func(d *configState) { d.PickerSelected = cur })
						}
					}))
					selRows = append(selRows, component.Row(component.Props{
						Width:          style.Full,
						JustifyContent: style.SpaceBetween,
						AlignItems:     style.Center,
						Gap:            1,
						FlexShrink:     style.Off,
					},
						component.Text(fmt.Sprintf("%d. %s", idx+1, val), style.Style{FG: t.FGHighlight, TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}),
						component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, rowBtns...),
					))
				}
				bodyNodes = append(bodyNodes, kit.GroupCard(t, "Selected", fmt.Sprintf("%d", len(data.PickerSelected)), nil, selRows...))
			}
			if len(optRows) > 0 {
				bodyNodes = append(bodyNodes, component.ScrollView(component.ScrollViewProps{
					Props: component.Props{Width: style.Full, MaxHeight: style.Cells(14)},
				}, component.Col(component.Props{Width: style.Full, Gap: 0}, optRows...)))
			}
			if data.PickerCustom {
				bodyNodes = append(bodyNodes, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "cfg-picker-custom", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(16)},
								Value: state.Bind(pickerCustomVal, setPickerCustomVal),
							},
							Placeholder: "Custom value...",
							OnSubmit: func(v string) {
								v = strings.TrimSpace(v)
								if v == "" {
									return
								}
								if isMulti {
									cur := slices.Clone(data.PickerSelected)
									if !slices.Contains(cur, v) {
										cur = append(cur, v)
									}
									updateData(func(d *configState) { d.PickerSelected = cur })
									setPickerCustomVal("")
									return
								}
								closePicker()
								save(pkKey, v, nil, false)
							},
						},
					}),
					kit.SecondaryBtn("cfg-picker-add", "Use", style.ToneAuto, func() {
						v := strings.TrimSpace(pickerCustomVal)
						if v == "" {
							return
						}
						if isMulti {
							cur := slices.Clone(data.PickerSelected)
							if !slices.Contains(cur, v) {
								cur = append(cur, v)
							}
							updateData(func(d *configState) { d.PickerSelected = cur })
							setPickerCustomVal("")
							return
						}
						closePicker()
						save(pkKey, v, nil, false)
					}),
				))
			}
			var acts []element.Node
			if isMulti {
				acts = append(acts,
					kit.SecondaryBtn("cfg-picker-cancel", "Cancel", style.ToneAuto, closePicker),
					kit.PrimaryBtn("cfg-picker-apply", "Save", style.Primary, func() {
						vals := slices.Clone(data.PickerSelected)
						closePicker()
						save(pkKey, vals, nil, false)
					}),
				)
			} else {
				acts = append(acts, kit.SecondaryBtn("cfg-picker-close", "Close", style.ToneAuto, closePicker))
			}
			overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
				ID:       "cfg-picker-dialog",
				Title:    data.PickerTitle,
				MaxWidth: 64,
				OnClose:  closePicker,
				Actions:  acts,
			}, component.Col(component.Props{Width: style.Full, Gap: 1}, bodyNodes...)))
		}

		// 4. Table / list-of-records editor modal
		if data.TableKey != "" {
			overlays = append(overlays, engines.SettingTableDialog(engines.SettingTableDialogProps{
				Runtime:   r,
				Key:       data.TableKey,
				Title:     data.TableTitle,
				OnClose:   func() { updateData(func(d *configState) { d.TableKey = "" }) },
				OnChanged: reload,
				OnNotice:  notify,
			}))
		}

		// 5. Raw file editor modal (opened only from System / Config)
		if data.RawKind != "" {
			overlays = append(overlays, engines.RawFileDialog(engines.RawFileDialogProps{
				Runtime:  r,
				Kind:     data.RawKind,
				Files:    data.RawFiles,
				OnClose:  func() { updateData(func(d *configState) { d.RawKind = "" }) },
				OnSaved:  reload,
				OnNotice: notify,
			}))
		}

		return overlays
	}

	return configEngine{
		Data:            data,
		Reload:          reload,
		Save:            save,
		Put:             put,
		Unset:           unset,
		ValidateText:    validateText,
		EditValue:       editValue,
		SetEditValue:    setEditValue,
		OpenPicker:      openPicker,
		OpenTable:       openTable,
		OpenRaw:         openRaw,
		RequestReset:    requestReset,
		RenderOverlays:  renderOverlays,
		RenderOwnedRows: renderOwnedRows,
	}
}

func rawEditableValue(st *configv1.Setting) string {
	if st == nil {
		return ""
	}
	if st.GetSecret() {
		raw := strings.TrimSpace(st.GetValue())
		if strings.HasPrefix(raw, "${") && strings.HasSuffix(raw, "}") {
			return raw
		}
		return ""
	}
	if inp := strings.TrimSpace(st.GetInput()); inp != "" {
		return inp
	}
	v := strings.TrimSpace(st.GetValue())
	if v == "null" || v == "''" || v == `""` {
		return ""
	}
	if len(v) >= 2 && ((v[0] == '\'' && v[len(v)-1] == '\'') || (v[0] == '"' && v[len(v)-1] == '"')) {
		return v[1 : len(v)-1]
	}
	return v
}

func isTableSetting(st *configv1.Setting) bool {
	if st == nil {
		return false
	}
	if st.GetKind() == configv1.Kind_KIND_TABLE {
		return true
	}
	return st.GetKind() == configv1.Kind_KIND_LIST && st.GetEntry() != nil && len(st.GetEntry().GetFields()) > 0
}

func besideResetMap(beside []string) map[string]string {
	if len(beside) == 0 {
		return nil
	}
	out := make(map[string]string, len(beside))
	for _, k := range beside {
		if t := strings.TrimSpace(k); t != "" {
			out[t] = icebath.ResetValue
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isVoiceKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	return strings.HasPrefix(k, "voice") || strings.HasPrefix(k, "tts") || strings.HasPrefix(k, "stt") || strings.HasPrefix(k, "wake_word") || strings.HasPrefix(k, "speech")
}
