package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type settingTableFieldPicker struct {
	Field    *configv1.Setting
	Opts     *configv1.OptionsResponse
	Selected []string
	Ordered  bool
	Loading  bool
}

type settingTableData struct {
	Rev         uint64
	Busy        bool
	Err         string
	Setting     *configv1.Setting
	FieldPicker *settingTableFieldPicker
	Consent     string
	ConsentDo   func()
}

// SettingTableDialogProps configures the entry editor of one table or list-of-records setting.
type SettingTableDialogProps struct {
	Runtime   *rt.Runtime
	Key       string
	Title     string
	OnClose   func()
	OnChanged func()
	OnNotice  func(string)
}

// SettingTableDialog lists the entries of a table or list-of-records setting and adds, edits, renames, reorders, and removes them.
var SettingTableDialog = component.New(func(c *state.Ctx, p SettingTableDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(settingTableData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	formOpen, setFormOpen := state.UseState(c, false)
	editing, setEditing := state.UseState(c, "")
	editingIdx, setEditingIdx := state.UseState(c, -1)
	entryName, setEntryName := state.UseState(c, "")
	edits, setEdits := state.UseState(c, map[string]string{})
	removing, setRemoving := state.UseState(c, "")
	removingIdx, setRemovingIdx := state.UseState(c, -1)
	fpFilter, setFpFilter := state.UseState(c, "")
	fpCustom, setFpCustom := state.UseState(c, "")

	updateData := func(fn func(*settingTableData)) {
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
	reload := func(bg context.Context) {
		resp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: p.Key})
		updateData(func(d *settingTableData) {
			d.Busy = false
			if err != nil {
				d.Err = rt.DescribeError(err).Message
				return
			}
			d.Setting = resp.GetSetting()
		})
	}

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Config == nil {
			return nil
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			reload(bg)
		}()
		return nil
	}, state.On(p.Runtime, p.Key))

	st := data.Setting
	schema := st.GetEntry()
	noun := cmp.Or(schema.GetNoun(), "entry")
	isList := st.GetKind() == configv1.Kind_KIND_LIST

	entries := map[string]any{}
	var listEntries []any
	if decoded, err := icebath.DecodeValue(st.GetValue()); err == nil {
		if isList {
			if sl, ok := decoded.([]any); ok {
				listEntries = sl
			}
		} else if m, ok := decoded.(map[string]any); ok {
			entries = m
		}
	}

	openForm := func(name string) {
		updateData(func(d *settingTableData) { d.Err = ""; d.FieldPicker = nil })
		setEditing(name)
		setEditingIdx(-1)
		setEntryName(name)
		setEdits(map[string]string{})
		setFormOpen(true)
	}
	openListForm := func(idx int) {
		updateData(func(d *settingTableData) { d.Err = ""; d.FieldPicker = nil })
		setEditing("")
		setEditingIdx(idx)
		setEntryName("")
		setEdits(map[string]string{})
		setFormOpen(true)
	}

	// run executes one change and asks for consent when the server requires it.
	run := func(call func(bg context.Context, consented bool) (string, error)) {
		if svcs == nil || svcs.Config == nil || storeRef.Current.Get().Busy {
			return
		}
		var attempt func(consented bool)
		attempt = func(consented bool) {
			updateData(func(d *settingTableData) { d.Busy, d.Err, d.Consent, d.ConsentDo = true, "", "", nil })
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				note, err := call(bg, consented)
				if err != nil {
					desc := rt.DescribeError(err)
					updateData(func(d *settingTableData) {
						d.Busy = false
						if desc.NeedsConsent && !consented {
							d.Consent, d.ConsentDo = desc.Message, func() { attempt(true) }
							return
						}
						d.Err = desc.Message
					})
					return
				}
				setFormOpen(false)
				notice(note)
				reload(bg)
				if p.OnChanged != nil {
					p.OnChanged()
				}
			}()
		}
		attempt(false)
	}

	// resolveFieldEdits converts typed number/duration strings using ConfigService.Validate when needed
	// so tags/units like "30s", "2GiB", "50%", or bare unit values encode accurately.
	resolveFieldEdits := func(bg context.Context, entryBase string, fields []*configv1.Setting, rawEdits map[string]string) (map[string]any, error) {
		out := map[string]any{}
		for _, f := range fields {
			typed, ok := rawEdits[f.GetKey()]
			if !ok {
				continue
			}
			trimmed := strings.TrimSpace(typed)
			if trimmed == "" || (f.GetSecret() && typed == "") {
				continue
			}
			if (f.GetKind() == configv1.Kind_KIND_NUMBER || f.GetKind() == configv1.Kind_KIND_DURATION) && svcs != nil && svcs.Config != nil && entryBase != "" && f.GetKey() != "" {
				if _, numErr := strconv.ParseFloat(trimmed, 64); numErr != nil || f.GetInputTag() != "" {
					resp, vErr := svcs.Config.Validate(bg, &configv1.ValidateRequest{
						Key:       entryBase + "." + f.GetKey(),
						Input:     &configv1.ValidateRequest_Text{Text: trimmed},
						Tag:       f.GetInputTag(),
						Consented: true,
					})
					if vErr == nil {
						if prob := resp.GetProblem(); prob != "" {
							return nil, errors.New(prob)
						}
						if resp.GetValue() != "" {
							out[f.GetKey()] = icebath.Encoded(resp.GetValue())
							continue
						}
					}
				}
			}
			val, err := entryValue(f, typed)
			if err != nil {
				return nil, err
			}
			out[f.GetKey()] = val
		}
		return out, nil
	}

	save := func() {
		if isList {
			var curItem any
			if editingIdx >= 0 && editingIdx < len(listEntries) {
				curItem = listEntries[editingIdx]
			}
			run(func(bg context.Context, consented bool) (string, error) {
				resolved, err := resolveFieldEdits(bg, "", schema.GetFields(), edits)
				if err != nil {
					return "", err
				}
				rec, err := setEntryMapWithEdits(curItem, schema.GetFields(), edits, resolved)
				if err != nil {
					return "", err
				}
				next := slices.Clone(listEntries)
				if editingIdx >= 0 && editingIdx < len(next) {
					next[editingIdx] = rec
				} else {
					next = append(next, rec)
				}
				encoded, err := icebath.EncodeValue(next)
				if err != nil {
					return "", err
				}
				resp, err := svcs.Config.Set(bg, &configv1.SetRequest{
					Key:       p.Key,
					Value:     encoded,
					Consented: consented,
				})
				if err != nil {
					return "", err
				}
				return cmp.Or(resp.GetNote(), "Saved "+noun), nil
			})
			return
		}

		from, to := editing, strings.TrimSpace(entryName)
		changed := len(edits) > 0 || from == ""
		run(func(bg context.Context, consented bool) (string, error) {
			if to != from || from == "" {
				resp, err := svcs.Config.Validate(bg, &configv1.ValidateRequest{
					Key:       p.Key,
					Input:     &configv1.ValidateRequest_Name{Name: to},
					From:      from,
					Consented: true,
				})
				if err != nil {
					return "", err
				}
				if resp.GetProblem() != "" {
					return "", errors.New(resp.GetProblem())
				}
			}
			entryKey := icebath.EntryKey(p.Key, cmp.Or(from, to))
			resolved, err := resolveFieldEdits(bg, entryKey, schema.GetFields(), edits)
			if err != nil {
				return "", err
			}
			value, err := setEntryWithResolvedEdits(entries[from], schema.GetFields(), edits, resolved)
			if err != nil {
				return "", err
			}
			note := "Saved " + to
			if changed {
				resp, err := svcs.Config.Set(bg, &configv1.SetRequest{
					Key:       entryKey,
					Value:     value,
					Consented: consented,
				})
				if err != nil {
					return "", err
				}
				note = cmp.Or(resp.GetNote(), note)
			}
			if from != "" && to != from {
				resp, err := svcs.Config.Rename(bg, &configv1.RenameRequest{
					Key:       icebath.EntryKey(p.Key, from),
					To:        to,
					RequestId: rand.Text(),
					Consented: consented,
				})
				if err != nil {
					return "", err
				}
				note = cmp.Or(resp.GetNote(), note)
			}
			return note, nil
		})
	}

	moveListRecord := func(fromIdx, toIdx int) {
		if fromIdx < 0 || toIdx < 0 || fromIdx >= len(listEntries) || toIdx >= len(listEntries) || fromIdx == toIdx {
			return
		}
		next := slices.Clone(listEntries)
		next[fromIdx], next[toIdx] = next[toIdx], next[fromIdx]
		run(func(bg context.Context, consented bool) (string, error) {
			encoded, err := icebath.EncodeValue(next)
			if err != nil {
				return "", err
			}
			resp, err := svcs.Config.Set(bg, &configv1.SetRequest{Key: p.Key, Value: encoded, Consented: consented})
			if err != nil {
				return "", err
			}
			return cmp.Or(resp.GetNote(), "Reordered "+p.Title), nil
		})
	}

	openFieldPicker := func(f *configv1.Setting, curVal string) {
		if f == nil {
			return
		}
		setFpFilter("")
		setFpCustom("")
		var curSel []string
		if f.GetKind() == configv1.Kind_KIND_LIST {
			if strings.HasPrefix(strings.TrimSpace(curVal), "[") {
				curSel = icebath.ValueList(curVal)
			} else {
				for _, item := range strings.Split(curVal, ",") {
					if s := strings.TrimSpace(item); s != "" {
						curSel = append(curSel, s)
					}
				}
			}
		}
		if f.GetPicks() == "" && f.GetPicker() == nil && len(f.GetOptions()) > 0 {
			updateData(func(d *settingTableData) {
				d.FieldPicker = &settingTableFieldPicker{
					Field:    f,
					Opts:     &configv1.OptionsResponse{Options: f.GetOptions(), Multi: f.GetKind() == configv1.Kind_KIND_LIST},
					Selected: curSel,
					Ordered:  f.GetOrdered(),
				}
			})
			return
		}
		if svcs == nil || svcs.Config == nil {
			return
		}
		updateData(func(d *settingTableData) {
			d.FieldPicker = &settingTableFieldPicker{Field: f, Selected: curSel, Ordered: f.GetOrdered(), Loading: true}
		})
		nameNow := cmp.Or(strings.TrimSpace(entryName), editing)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			req := &configv1.OptionsRequest{Picks: f.GetPicks()}
			if !isList && nameNow != "" && f.GetKey() != "" {
				req.Key = icebath.EntryKey(p.Key, nameNow) + "." + f.GetKey()
			}
			resp, err := svcs.Config.Options(bg, req)
			updateData(func(d *settingTableData) {
				if d.FieldPicker == nil || d.FieldPicker.Field.GetKey() != f.GetKey() {
					return
				}
				d.FieldPicker.Loading = false
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					d.FieldPicker = nil
					return
				}
				d.FieldPicker.Opts = resp
				if resp.GetMulti() && len(d.FieldPicker.Selected) == 0 {
					for _, o := range resp.GetOptions() {
						if o.GetCurrent() && o.GetValue() != "" && !slices.Contains(d.FieldPicker.Selected, o.GetValue()) {
							d.FieldPicker.Selected = append(d.FieldPicker.Selected, o.GetValue())
						}
					}
				}
			})
		}()
	}

	applyFieldPick := func(f *configv1.Setting, val string, sets map[string]string) {
		next := maps.Clone(edits)
		next[f.GetKey()] = val
		// Apply Picker.Beside / Option.Sets sibling keys relative to this entry.
		for bk, bv := range sets {
			sibKey := setMatchEntrySiblingKey(bk, f, schema.GetFields())
			if sibKey != "" {
				if bv == "" || bv == icebath.ResetValue {
					next[sibKey] = ""
				} else {
					next[sibKey] = icebath.ValueText(bv)
				}
			}
		}
		// If clearing a paired field, clear its CoveredBy siblings too.
		if val == "" {
			for _, sf := range schema.GetFields() {
				if sf.GetCoveredBy() == f.GetKey() {
					next[sf.GetKey()] = ""
				}
			}
		}
		setEdits(next)
		updateData(func(d *settingTableData) { d.FieldPicker = nil })
	}

	if data.Consent != "" {
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "set-table-consent",
			Title:        "Confirm change to " + p.Title,
			Message:      data.Consent,
			ConfirmLabel: "Confirm",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { updateData(func(d *settingTableData) { d.Consent, d.ConsentDo = "", nil }) },
			OnConfirm:    data.ConsentDo,
		})
	}
	if removing != "" {
		name := removing
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "set-table-remove",
			Title:        "Remove " + name + "?",
			Message:      "This removes " + name + " and its fields from " + p.Title + ".",
			ConfirmLabel: "Remove",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setRemoving("") },
			OnConfirm: func() {
				setRemoving("")
				run(func(bg context.Context, consented bool) (string, error) {
					resp, err := svcs.Config.Unset(bg, &configv1.UnsetRequest{
						Key:       icebath.EntryKey(p.Key, name),
						RequestId: rand.Text(),
						Consented: consented,
					})
					if err != nil {
						return "", err
					}
					if !resp.GetFound() {
						return cmp.Or(resp.GetNote(), name+" was already removed"), nil
					}
					return cmp.Or(resp.GetNote(), "Removed "+name), nil
				})
			},
		})
	}
	if removingIdx >= 0 && removingIdx < len(listEntries) {
		idx := removingIdx
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "set-table-remove",
			Title:        fmt.Sprintf("Remove %s #%d?", noun, idx+1),
			Message:      "This removes the selected item from " + p.Title + ".",
			ConfirmLabel: "Remove",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setRemovingIdx(-1) },
			OnConfirm: func() {
				setRemovingIdx(-1)
				next := append(slices.Clone(listEntries[:idx]), listEntries[idx+1:]...)
				run(func(bg context.Context, consented bool) (string, error) {
					encoded, err := icebath.EncodeValue(next)
					if err != nil {
						return "", err
					}
					resp, err := svcs.Config.Set(bg, &configv1.SetRequest{Key: p.Key, Value: encoded, Consented: consented})
					if err != nil {
						return "", err
					}
					return cmp.Or(resp.GetNote(), "Removed "+noun), nil
				})
			},
		})
	}

	if fp := data.FieldPicker; fp != nil {
		closeFP := func() { updateData(func(d *settingTableData) { d.FieldPicker = nil }) }
		f := fp.Field
		multi := fp.Opts.GetMulti() || f.GetKind() == configv1.Kind_KIND_LIST
		allowCustom := fp.Opts.GetAllowCustom() || f.GetPicker().GetAllowCustom()
		searchable := f.GetPicker().GetSearchable() || len(fp.Opts.GetOptions()) > 8
		showSearch := searchable && len(fp.Opts.GetOptions()) > 0
		var fpBody []element.Node
		if fp.Loading {
			fpBody = append(fpBody, kit.LoadingRow(t, "Loading options..."))
		} else {
			if multi && len(fp.Selected) > 0 {
				var selRows []element.Node
				for i, val := range fp.Selected {
					idx, v := i, val
					var acts []element.Node
					if fp.Ordered && len(fp.Selected) > 1 {
						if idx > 0 {
							acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("tfp-up-%d", idx), "↑", style.ToneAuto, func() {
								updateData(func(d *settingTableData) {
									if d.FieldPicker != nil && idx > 0 && idx < len(d.FieldPicker.Selected) {
										s := slices.Clone(d.FieldPicker.Selected)
										s[idx], s[idx-1] = s[idx-1], s[idx]
										d.FieldPicker.Selected = s
									}
								})
							}))
						}
						if idx < len(fp.Selected)-1 {
							acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("tfp-down-%d", idx), "↓", style.ToneAuto, func() {
								updateData(func(d *settingTableData) {
									if d.FieldPicker != nil && idx >= 0 && idx+1 < len(d.FieldPicker.Selected) {
										s := slices.Clone(d.FieldPicker.Selected)
										s[idx], s[idx+1] = s[idx+1], s[idx]
										d.FieldPicker.Selected = s
									}
								})
							}))
						}
					}
					acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("tfp-rm-%d", idx), "Remove", style.Danger, func() {
						updateData(func(d *settingTableData) {
							if d.FieldPicker != nil {
								d.FieldPicker.Selected = slices.DeleteFunc(slices.Clone(d.FieldPicker.Selected), func(s string) bool { return s == v })
							}
						})
					}))
					selRows = append(selRows, kit.ListRow(t, v, "", "", acts...))
				}
				if card := kit.GroupCard(t, fmt.Sprintf("Selected (%d)", len(fp.Selected)), "", nil, selRows...); card != nil {
					fpBody = append(fpBody, card)
				}
			}
			if showSearch {
				fpBody = append(fpBody, component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "tfp-filter", Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(fpFilter, setFpFilter),
						},
						Placeholder: "Filter options...",
					},
					Prefix: "⌕ ",
				}))
			}
			needle := strings.ToLower(strings.TrimSpace(fpFilter))
			var optRows []element.Node
			if !multi && (f.GetEmpty() || !f.GetNeed()) && needle == "" {
				optRows = append(optRows, kit.ListRow(t, cmp.Or(f.GetZero(), "Not set"), "", "Clear this field",
					kit.SecondaryBtn("tfp-clear", "Choose", style.ToneAuto, func() { applyFieldPick(f, "", nil) })))
			}
			for _, o := range fp.Opts.GetOptions() {
				opt := o
				lbl := cmp.Or(opt.GetTitle(), opt.GetValue())
				if needle != "" && !strings.Contains(strings.ToLower(lbl+" "+opt.GetDescription()+" "+opt.GetValue()), needle) {
					continue
				}
				meta := strings.Trim(opt.GetGroup()+" · "+opt.GetBadge(), " ·")
				var act element.Node
				if multi {
					if slices.Contains(fp.Selected, opt.GetValue()) {
						act = kit.SecondaryBtn("tfp-opt-"+opt.GetValue(), "Selected", style.Primary, func() {
							updateData(func(d *settingTableData) {
								if d.FieldPicker != nil {
									d.FieldPicker.Selected = slices.DeleteFunc(slices.Clone(d.FieldPicker.Selected), func(s string) bool { return s == opt.GetValue() })
								}
							})
						})
					} else if opt.GetUnavailable() {
						act = component.Text("Unavailable", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone})
					} else {
						act = kit.SecondaryBtn("tfp-opt-"+opt.GetValue(), "Add", style.ToneAuto, func() {
							updateData(func(d *settingTableData) {
								if d.FieldPicker != nil && !slices.Contains(d.FieldPicker.Selected, opt.GetValue()) {
									d.FieldPicker.Selected = append(slices.Clone(d.FieldPicker.Selected), opt.GetValue())
								}
							})
						})
					}
				} else if opt.GetUnavailable() {
					act = component.Text("Unavailable", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone})
				} else {
					act = kit.SecondaryBtn("tfp-opt-"+opt.GetValue(), "Choose", style.ToneAuto, func() {
						applyFieldPick(f, opt.GetValue(), opt.GetSets())
					})
				}
				if len(optRows) > 0 {
					optRows = append(optRows, kit.Hairline(t, 1))
				}
				optRows = append(optRows, kit.ListRow(t, lbl, meta, opt.GetDescription(), act))
			}
			if len(optRows) == 0 && !allowCustom {
				fpBody = append(fpBody, component.Text("No matching options.", style.Style{FG: t.FGSecondary}))
			} else if len(optRows) > 0 {
				fpBody = append(fpBody, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, optRows...))
			}
			if allowCustom {
				addCust := func(v string) {
					v = strings.TrimSpace(v)
					if v == "" {
						return
					}
					if multi {
						updateData(func(d *settingTableData) {
							if d.FieldPicker != nil && !slices.Contains(d.FieldPicker.Selected, v) {
								d.FieldPicker.Selected = append(slices.Clone(d.FieldPicker.Selected), v)
							}
						})
						setFpCustom("")
					} else {
						applyFieldPick(f, v, nil)
					}
				}
				btnLbl := "Use"
				if multi {
					btnLbl = "Add"
				}
				if len(optRows) > 0 || showSearch {
					fpBody = append(fpBody, kit.Hairline(t, 1))
				}
				fpBody = append(fpBody, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "tfp-custom", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, AutoFocus: !showSearch},
								Value: state.Bind(fpCustom, setFpCustom),
							},
							Placeholder: "Or enter custom value...",
							OnSubmit:    addCust,
						},
					}),
					kit.PrimaryBtn("tfp-custom-apply", btnLbl, style.Primary, func() { addCust(fpCustom) }),
				))
			}
		}
		var fpActs []element.Node
		fpActs = append(fpActs, kit.SecondaryBtn("tfp-cancel", "Back", style.ToneAuto, closeFP))
		if multi && !fp.Loading {
			fpActs = append(fpActs, kit.PrimaryBtn("tfp-save", "Apply", style.Primary, func() {
				encoded, _ := icebath.EncodeValue(fp.Selected)
				applyFieldPick(f, encoded, nil)
			}))
		}
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "set-table-field-picker",
			Title:    cmp.Or(f.GetTitle(), f.GetKey()),
			Subtitle: f.GetDescription(),
			MaxWidth: 68,
			OnClose:  closeFP,
			Actions:  fpActs,
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, fpBody...))
	}

	var body []element.Node
	if data.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if formOpen {
		title := "Add " + noun
		if isList {
			if editingIdx >= 0 {
				title = fmt.Sprintf("Edit %s #%d", noun, editingIdx+1)
			}
		} else if editing != "" {
			title = "Edit " + editing
		}

		var heldEntry any
		if isList {
			if editingIdx >= 0 && editingIdx < len(listEntries) {
				heldEntry = listEntries[editingIdx]
			}
		} else {
			heldEntry = entries[editing]
			var nameCtrl element.Node
			if len(schema.GetNames()) > 0 {
				opts := make([]component.Choice[string], 0, len(schema.GetNames()))
				for _, n := range schema.GetNames() {
					opts = append(opts, component.Choice[string]{
						Item:  component.Item{Label: cmp.Or(n.GetTitle(), n.GetValue()), Description: n.GetDescription(), Disabled: n.GetUnavailable()},
						Value: n.GetValue(),
					})
				}
				nameCtrl = component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "set-table-name", Width: style.Full, Material: style.Panel, Elevation: style.Flat},
						Value: state.Bind(entryName, setEntryName),
					},
					Choices:     component.Choices[string]{Options: opts, Filter: component.Filter{Show: len(opts) > 8, Placeholder: "Search..."}},
					Placeholder: "Select...",
				})
			} else {
				nameCtrl = component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "set-table-name", Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: editing == ""},
							Value: state.Bind(entryName, setEntryName),
						},
						OnSubmit: func(string) { save() },
					},
				})
			}
			body = append(body, setTableStackedField(t, cmp.Or(schema.GetName(), "Name"), "Required", "", nameCtrl))
		}

		fields := schema.GetFields()
		if len(fields) == 0 {
			// Free-form table (e.g. lsp.servers.<name>.options): edit raw YAML/scalar entry value.
			curVal, edited := edits[""]
			if !edited {
				curVal = entryText(heldEntry)
			}
			if len(body) > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			body = append(body, setTableStackedField(t, "Value", "", "YAML or text value for this entry.",
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID: "set-field-value",
					Value: state.Bind(curVal, func(v string) {
						next := maps.Clone(edits)
						next[""] = v
						setEdits(next)
					}),
					Placeholder:   "Value or YAML...",
					MinRows:       2,
					MaxRows:       6,
					SubmitOnEnter: false,
					InModal:       true,
					OnSubmit:      func(string) { save() },
				}),
			))
		} else {
			groupTitles := make(map[string]string, len(schema.GetGroups()))
			for _, g := range schema.GetGroups() {
				groupTitles[g.GetValue()] = g.GetTitle()
			}
			lastGroup := ""
			for _, f := range fields {
				if f.GetInternal() || f.GetCoveredBy() != "" {
					continue
				}
				field := f
				key := field.GetKey()
				grpKey := setFieldGroupPrefix(key, groupTitles)
				if grpKey != "" && grpKey != lastGroup {
					lastGroup = grpKey
					if len(body) > 0 {
						body = append(body, kit.Hairline(t, 1))
					}
					body = append(body, component.Text(cmp.Or(groupTitles[grpKey], grpKey), style.Style{FG: t.FGHighlight, Attrs: style.Bold}))
				} else if len(body) > 0 {
					body = append(body, kit.Hairline(t, 1))
				}
				held := entryField(heldEntry, key)
				body = append(body, entryFieldRow(t, field, held, edits, func(v string) {
					next := maps.Clone(edits)
					next[key] = v
					setEdits(next)
				}, func(cur string) { openFieldPicker(field, cur) }, save))
			}
		}
		if data.Busy {
			body = append(body, kit.LoadingRow(t, "Saving..."))
		}
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "set-table-form",
			Title:    title,
			Subtitle: p.Title,
			MaxWidth: 76,
			OnClose:  func() { setFormOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("set-table-form-cancel", "Cancel", style.ToneAuto, func() { setFormOpen(false) }),
				kit.PrimaryBtn("set-table-form-save", "Save", style.Primary, save),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
	}

	locked := st.GetLocked()
	if st == nil {
		if data.Err == "" {
			body = append(body, kit.LoadingRow(t, "Loading entries..."))
		}
	} else if (isList && len(listEntries) == 0) || (!isList && len(entries) == 0) {
		body = append(body, component.Text(cmp.Or(st.GetZero(), "No entries"), style.Style{FG: t.FGSecondary}))
	}
	if locked != "" {
		body = append(body, component.Text(locked, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
	}
	if isList {
		for i, item := range listEntries {
			idx := i
			if i > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			var acts []element.Node
			if locked == "" {
				if st.GetOrdered() && len(listEntries) > 1 {
					if idx > 0 {
						acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("set-table-up-%d", idx), "↑", style.ToneAuto, func() { moveListRecord(idx, idx-1) }))
					}
					if idx < len(listEntries)-1 {
						acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("set-table-down-%d", idx), "↓", style.ToneAuto, func() { moveListRecord(idx, idx+1) }))
					}
				}
				acts = append(acts,
					kit.SecondaryBtn(fmt.Sprintf("set-table-edit-%d", idx), "Edit", style.ToneAuto, func() { openListForm(idx) }),
					kit.SecondaryBtn(fmt.Sprintf("set-table-rm-%d", idx), "Remove", style.Danger, func() { setRemovingIdx(idx) }),
				)
			}
			rowTitle := fmt.Sprintf("%s #%d", strings.ToUpper(noun[:1])+noun[1:], idx+1)
			body = append(body, kit.ListRow(t, rowTitle, "", entrySummary(schema.GetFields(), item), acts...))
		}
	} else {
		for i, name := range slices.Sorted(maps.Keys(entries)) {
			entryKey := name
			if i > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			var acts []element.Node
			if locked == "" {
				acts = append(acts,
					kit.SecondaryBtn("set-table-edit-"+entryKey, "Edit", style.ToneAuto, func() { openForm(entryKey) }),
					kit.SecondaryBtn("set-table-rm-"+entryKey, "Remove", style.Danger, func() { setRemoving(entryKey) }),
				)
			}
			body = append(body, kit.ListRow(t, entryKey, "", entrySummary(schema.GetFields(), entries[entryKey]), acts...))
		}
	}
	actions := []element.Node{kit.SecondaryBtn("set-table-done", "Close", style.ToneAuto, p.OnClose)}
	if st != nil && locked == "" {
		actions = append(actions, kit.PrimaryBtn("set-table-add", "Add "+noun, style.Primary, func() {
			if isList {
				openListForm(-1)
			} else {
				openForm("")
			}
		}))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "set-table-dialog",
		Title:    p.Title,
		Subtitle: st.GetDescription(),
		MaxWidth: 76,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

// setFieldGroupPrefix returns the longest matching Entry.Groups prefix for a dotted field key.
func setFieldGroupPrefix(key string, groupTitles map[string]string) string {
	best := ""
	for g := range groupTitles {
		if strings.HasPrefix(key, g+".") && len(g) > len(best) {
			best = g
		}
	}
	return best
}

// setMatchEntrySiblingKey resolves an Option.Sets full key (e.g. "agent.mixtures.presets.foo.provider")
// back to the declared sibling field key within the entry (e.g. "provider").
func setMatchEntrySiblingKey(fullKey string, owner *configv1.Setting, fields []*configv1.Setting) string {
	for _, f := range fields {
		fk := f.GetKey()
		if fk == "" {
			continue
		}
		if fullKey == fk || strings.HasSuffix(fullKey, "."+fk) {
			return fk
		}
	}
	if pk := owner.GetPicker(); pk != nil {
		for _, bk := range pk.GetBeside() {
			if fullKey == bk || strings.HasSuffix(fullKey, "."+bk) {
				if dot := strings.LastIndex(bk, "."); dot >= 0 && dot+1 < len(bk) {
					return bk[dot+1:]
				}
				return bk
			}
		}
	}
	return ""
}

// setTableStackedField renders a modal form field with its label and description cleanly stacked above a full-width control.
func setTableStackedField(t style.Theme, title, meta, desc string, control element.Node) element.Node {
	var head []element.Node
	head = append(head, component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapWord}))
	if meta != "" {
		head = append(head, component.Text(meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}))
	}
	nodes := []element.Node{
		component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, FlexShrink: style.Off}, head...),
		control,
	}
	if desc = strings.TrimSpace(desc); desc != "" {
		nodes = append(nodes, component.Text(desc, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, nodes...)
}

// entryFieldRow renders one declared field of a table entry with the control for its kind.
func entryFieldRow(t style.Theme, f *configv1.Setting, held any, edits map[string]string, set func(string), onPick func(cur string), save func()) element.Node {
	key := cmp.Or(f.GetKey(), "value")
	cur, edited := edits[f.GetKey()]
	if !edited {
		cur = entryText(held)
	}
	meta := cmp.Or(f.GetInputTag(), f.GetUnit())
	if f.GetNeed() {
		meta = strings.Trim("Required · "+meta, " ·")
	}

	var control element.Node
	stacked := false
	switch {
	case f.GetPicks() != "" || f.GetPicker() != nil || (f.GetKind() == configv1.Kind_KIND_LIST && len(f.GetOptions()) > 0):
		disp := cur
		if disp == "" {
			disp = cmp.Or(f.GetDefaultShown(), f.GetZero(), "Choose...")
		}
		control = kit.MarkTall(component.Button(component.ButtonProps{
			Props: component.Props{
				ID:             "set-field-pick-" + key,
				Width:          style.Cells(32),
				Material:       style.Panel,
				Elevation:      style.Flat,
				JustifyContent: style.SpaceBetween,
				FlexShrink:     style.Off,
				OnClick: func(*event.MouseEvent) {
					if onPick != nil {
						onPick(cur)
					}
				},
			},
		},
			component.Text(disp, style.Style{FG: t.FG, TextWrap: style.WrapTruncate}),
			component.Text("⌄", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		))

	case f.GetKind() == configv1.Kind_KIND_TOGGLE:
		if cur == "" {
			cur = icebath.ValueText(f.GetDefaultValue())
		}
		control = component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "set-field-" + key},
				Value: state.Bind(cur == "true", func(on bool) { set(strconv.FormatBool(on)) }),
			},
		})
	case f.GetKind() == configv1.Kind_KIND_CHOICE && len(f.GetOptions()) > 0:
		var opts []component.Choice[string]
		hasEmpty := false
		for _, o := range f.GetOptions() {
			if o.GetValue() == "" {
				hasEmpty = true
			}
			opts = append(opts, component.Choice[string]{
				Item:  component.Item{Label: cmp.Or(o.GetTitle(), o.GetValue(), f.GetZero(), "Not set"), Description: o.GetDescription(), Disabled: o.GetUnavailable()},
				Value: o.GetValue(),
			})
		}
		if (f.GetEmpty() || !f.GetNeed()) && !hasEmpty {
			opts = append([]component.Choice[string]{{Item: component.Item{Label: cmp.Or(f.GetZero(), "Default")}, Value: ""}}, opts...)
		}
		control = component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "set-field-" + key, Width: style.Cells(32), Material: style.Panel, Elevation: style.Flat},
				Value: state.Bind(cur, set),
			},
			Choices:     component.Choices[string]{Options: opts},
			Placeholder: cmp.Or(f.GetZero(), "Select..."),
		})
	case f.GetKind() == configv1.Kind_KIND_TEXT && len(f.GetNames()) > 0:
		opts := make([]component.Choice[string], 0, len(f.GetNames())+2)
		hasCur := cur == ""
		if f.GetEmpty() || !f.GetNeed() {
			opts = append(opts, component.Choice[string]{Item: component.Item{Label: cmp.Or(f.GetZero(), "Default")}, Value: ""})
		}
		for _, n := range f.GetNames() {
			if n.GetValue() == cur {
				hasCur = true
			}
			opts = append(opts, component.Choice[string]{
				Item:  component.Item{Label: cmp.Or(n.GetTitle(), n.GetValue()), Description: n.GetDescription(), Group: n.GetGroup(), Disabled: n.GetUnavailable()},
				Value: n.GetValue(),
			})
		}
		if !hasCur && cur != "" {
			opts = append([]component.Choice[string]{{Item: component.Item{Label: cur}, Value: cur}}, opts...)
		}
		control = component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "set-field-" + key, Width: style.Cells(32), Material: style.Panel, Elevation: style.Flat},
				Value: state.Bind(cur, set),
			},
			Choices: component.Choices[string]{
				Options:  opts,
				Filter:   component.Filter{Show: len(opts) > 8, Placeholder: "Search..."},
				OnCustom: func(q string) { set(strings.TrimSpace(q)) },
			},
			Placeholder: cmp.Or(f.GetDefaultShown(), f.GetZero(), "Select..."),
		})
	default:
		placeholder := cmp.Or(f.GetDefaultShown(), f.GetZero())
		var mask rune
		if f.GetSecret() {
			mask = '•'
			if !edited && cur != "" && !strings.Contains(cur, "${") {
				cur, placeholder = "", "Saved · replace"
			}
			if strings.Contains(cur, "${") {
				mask = 0
			}
		} else if f.GetKind() == configv1.Kind_KIND_LIST && placeholder == "" {
			placeholder = "Comma separated"
		}
		useArea := !f.GetSecret() && (f.GetKind() == configv1.Kind_KIND_TABLE || f.GetKind() == configv1.Kind_KIND_LIST || f.GetKind() == configv1.Kind_KIND_TEXT)
		if useArea {
			stacked = true
			minRows := 1
			if f.GetKind() == configv1.Kind_KIND_TABLE {
				minRows = 2
			}
			control = kit.AutoTextArea(kit.AutoTextAreaProps{
				ID:            "set-field-" + key,
				Value:         state.Bind(cur, set),
				Placeholder:   placeholder,
				MinRows:       minRows,
				MaxRows:       5,
				SubmitOnEnter: f.GetKind() != configv1.Kind_KIND_TABLE,
				InModal:       true,
				OnSubmit:      func(string) { save() },
			})
		} else if f.GetSecret() {
			stacked = true
			control = component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "set-field-" + key, Width: style.Full, Material: style.Panel, Elevation: style.Flat},
						Value: state.Bind(cur, set),
					},
					Placeholder: placeholder,
					OnSubmit:    func(string) { save() },
				},
				Mask: mask,
			})
		} else {
			control = component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "set-field-" + key, Width: style.Cells(26), Material: style.Panel, Elevation: style.Flat},
						Value: state.Bind(cur, set),
					},
					Placeholder: placeholder,
					OnSubmit:    func(string) { save() },
				},
				Mask: mask,
			})
		}
	}
	if stacked {
		return setTableStackedField(t, cmp.Or(f.GetTitle(), key), meta, f.GetDescription(), control)
	}
	return kit.ListRow(t, cmp.Or(f.GetTitle(), key), meta, f.GetDescription(), control)
}

// entryField returns the value a decoded entry holds for a field key, where a dot names a nested group.
func entryField(entry any, key string) any {
	if key == "" {
		return entry
	}
	for _, part := range strings.Split(key, ".") {
		m, ok := entry.(map[string]any)
		if !ok {
			return nil
		}
		entry = m[part]
	}
	return entry
}

// entryText returns a decoded value as editable text: plain lists comma separated, anything nested as flow YAML.
func entryText(v any) string {
	switch held := v.(type) {
	case nil:
		return ""
	case []any:
		items := make([]string, 0, len(held))
		for _, item := range held {
			s, ok := item.(string)
			if !ok || s == "" || strings.Contains(s, ",") {
				text, _ := icebath.EncodeValue(held)
				return text
			}
			items = append(items, s)
		}
		return strings.Join(items, ", ")
	case map[string]any:
		text, _ := icebath.EncodeValue(held)
		return text
	}
	return fmt.Sprint(v)
}

// entryValue turns the text typed for a field into the value to send.
func entryValue(f *configv1.Setting, typed string) (any, error) {
	typed = strings.TrimSpace(typed)
	switch f.GetKind() {
	case configv1.Kind_KIND_TOGGLE:
		return typed == "true", nil
	case configv1.Kind_KIND_NUMBER:
		if _, err := strconv.ParseFloat(typed, 64); err == nil {
			return icebath.Encoded(typed), nil
		}
		return typed, nil
	case configv1.Kind_KIND_DURATION:
		if _, err := strconv.ParseFloat(typed, 64); err == nil {
			return icebath.Encoded(typed), nil
		}
		if d, err := time.ParseDuration(typed); err == nil {
			secs := d.Seconds()
			if secs == float64(int64(secs)) {
				return int64(secs), nil
			}
			return secs, nil
		}
		return typed, nil
	case configv1.Kind_KIND_LIST:
		if strings.HasPrefix(typed, "[") {
			return icebath.DecodeValue(typed)
		}
		var items []string
		for _, item := range strings.Split(typed, ",") {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, item)
			}
		}
		return items, nil
	case configv1.Kind_KIND_TABLE:
		return icebath.DecodeValue(typed)
	}
	return typed, nil
}

// setEntryMapWithEdits applies edited fields to a decoded record map without encoding the whole map yet.
func setEntryMapWithEdits(entry any, fields []*configv1.Setting, edits map[string]string, resolved map[string]any) (map[string]any, error) {
	group := map[string]any{}
	if existing, ok := entry.(map[string]any); ok {
		maps.Copy(group, existing)
	}
	for _, f := range fields {
		typed, ok := edits[f.GetKey()]
		if !ok || (f.GetSecret() && typed == "") {
			continue
		}
		parts := strings.Split(f.GetKey(), ".")
		at := group
		for _, part := range parts[:len(parts)-1] {
			next, ok := at[part].(map[string]any)
			if !ok {
				next = map[string]any{}
				at[part] = next
			}
			at = next
		}
		if strings.TrimSpace(typed) == "" {
			delete(at, parts[len(parts)-1])
			continue
		}
		var value any
		if rv, has := resolved[f.GetKey()]; has {
			value = rv
		} else {
			var err error
			value, err = entryValue(f, typed)
			if err != nil {
				return nil, err
			}
		}
		at[parts[len(parts)-1]] = value
	}
	return group, nil
}

// entryWithEdits applies the edited fields to a decoded entry and returns the whole entry as single-line YAML.
func entryWithEdits(entry any, fields []*configv1.Setting, edits map[string]string) (string, error) {
	return setEntryWithResolvedEdits(entry, fields, edits, nil)
}

func setEntryWithResolvedEdits(entry any, fields []*configv1.Setting, edits map[string]string, resolved map[string]any) (string, error) {
	// Free-form table (no declared fields): edits[""] holds the entry's value.
	if len(fields) == 0 {
		typed, ok := edits[""]
		if !ok {
			if entry == nil {
				return icebath.BlankValue, nil
			}
			return icebath.EncodeValue(entry)
		}
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return icebath.BlankValue, nil
		}
		if decoded, err := icebath.DecodeValue(trimmed); err == nil {
			return icebath.EncodeValue(decoded)
		}
		return icebath.EncodeValue(typed)
	}
	if len(fields) == 1 && fields[0].GetKey() == "" {
		typed, ok := edits[""]
		if !ok || (fields[0].GetSecret() && typed == "") {
			if entry == nil {
				return icebath.BlankValue, nil
			}
			return icebath.EncodeValue(entry)
		}
		if rv, has := resolved[""]; has {
			return icebath.EncodeValue(rv)
		}
		value, err := entryValue(fields[0], typed)
		if err != nil {
			return "", err
		}
		return icebath.EncodeValue(value)
	}
	group, err := setEntryMapWithEdits(entry, fields, edits, resolved)
	if err != nil {
		return "", err
	}
	return icebath.EncodeValue(group)
}

// entrySummary returns the first fields an entry sets, secrets left out.
func entrySummary(fields []*configv1.Setting, entry any) string {
	if len(fields) == 0 {
		return entryText(entry)
	}
	var parts []string
	for _, f := range fields {
		text := entryText(entryField(entry, f.GetKey()))
		if text == "" || f.GetSecret() {
			continue
		}
		if f.GetKey() != "" {
			text = f.GetTitle() + ": " + text
		}
		if parts = append(parts, text); len(parts) == 3 {
			break
		}
	}
	return strings.Join(parts, " · ")
}
