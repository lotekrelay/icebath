package views

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type providerDialogData struct {
	Rev           uint64
	Busy          bool
	Err           string
	Said          string
	ModelsLoading bool
	Models        *providerv1.ModelsResponse
	Limits        *providerv1.LimitsResponse
	Status        *providerv1.StatusResponse
	StatusLoading bool
	Usage         *providerv1.AccountUsage
	UsageLoading  bool
	UsageErr      string
	Job           *runnerv1.Job
	LoadingModel  string
	LoadedModels  map[string]bool
	NeedsKey      *providerv1.SetAddressResponse
	AccountOrder  string
}

// providerOverride is the open override form: capability limits or request timeouts of one model.
type providerOverride struct {
	Timeouts bool
	New      bool
	Model    string
	Vals     map[string]string
}

// ProviderDialogProps configures the settings dialog of one configured provider.
type ProviderDialogProps struct {
	Runtime   *rt.Runtime
	Provider  *providerv1.Provider
	OnChanged func(from string, updated *providerv1.Provider)
	OnConfirm func(*confirmModelAction)
	OnClose   func()
	OnNotice  func(string)
}

const providerModelRows = 40

// modelsCompactBtn renders a 1-row keyboard-focusable action button for dense model rows.
func modelsCompactBtn(id, label string, fg style.Color, disabled bool, onClick func()) *element.Element {
	return component.Button(component.ButtonProps{
		Props: component.Props{
			ID:         id,
			Label:      label,
			Material:   style.Plain,
			Height:     style.Cells(1),
			FG:         fg,
			Disabled:   disabled,
			FlexShrink: style.Off,
			OnClick: func(*event.MouseEvent) {
				if !disabled && onClick != nil {
					onClick()
				}
			},
		},
	})
}

// ProviderDialog edits the address, model list, overrides and account policy of one provider.
var ProviderDialog = component.New(func(c *state.Ctx, p ProviderDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(providerDialogData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	modelsSeqRef := state.UseRef(c, &atomic.Uint64{})
	limitsSeqRef := state.UseRef(c, &atomic.Uint64{})
	statusSeqRef := state.UseRef(c, &atomic.Uint64{})
	usageSeqRef := state.UseRef(c, &atomic.Uint64{})
	data := state.Use(c, storeRef.Current)

	prov := p.Provider
	pname := prov.GetName()
	title := prov.GetDisplayName()
	if title == "" {
		title = pname
	}

	tab, setTab := state.UseState(c, "general")
	name, setName := state.UseState(c, title)
	address, setAddress := state.UseState(c, prov.GetBaseUrl())
	newKey, setNewKey := state.UseState(c, "")
	modelFilter, setModelFilter := state.UseState(c, "")
	override, setOverride := state.UseState[*providerOverride](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		setName(title)
		setAddress(prov.GetBaseUrl())
		return nil
	}, state.On(pname, title, prov.GetBaseUrl()))

	updateData := func(fn func(*providerDialogData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	svcs := p.Runtime.Services()
	ready := svcs != nil && svcs.Providers != nil

	orderSeqRef := state.UseRef(c, &atomic.Uint64{})
	state.UseEffect(c, func() state.Cleanup {
		sec := strings.TrimSpace(prov.GetSection())
		if svcs == nil || svcs.Config == nil || sec == "" {
			return nil
		}
		seq := orderSeqRef.Current.Add(1)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: sec + ".account"})
			if err != nil || orderSeqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			val := strings.TrimSpace(icebath.ValueText(resp.GetSetting().GetValue()))
			updateData(func(d *providerDialogData) { d.AccountOrder = val })
		}()
		return nil
	}, state.On(p.Runtime, pname, prov.GetSection()))

	// run performs one provider call and shows its message or error in the dialog footer.
	run := func(fn func(context.Context) (string, error)) {
		if !ready || data.Busy {
			return
		}
		updateData(func(d *providerDialogData) { d.Busy, d.Err, d.Said = true, "", "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			said, err := fn(bg)
			updateData(func(d *providerDialogData) {
				d.Busy = false
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				} else {
					d.Said = strings.TrimSpace(said)
				}
			})
		}()
	}

	loadModels := func(refresh bool) {
		if !ready {
			return
		}
		seq := modelsSeqRef.Current.Add(1)
		updateData(func(d *providerDialogData) { d.ModelsLoading = true })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.Providers.Models(bg, &providerv1.ModelsRequest{Provider: pname, Refresh: refresh})
			if modelsSeqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			updateData(func(d *providerDialogData) {
				d.ModelsLoading = false
				if err != nil {
					d.Models = &providerv1.ModelsResponse{Unlisted: rt.DescribeError(err).Message}
					return
				}
				d.Models = resp
			})
		}()
	}
	loadLimits := func() {
		if !ready {
			return
		}
		seq := limitsSeqRef.Current.Add(1)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Providers.Limits(bg, &providerv1.LimitsRequest{})
			if limitsSeqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			updateData(func(d *providerDialogData) {
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					return
				}
				d.Limits = resp
			})
		}()
	}
	loadStatus := func(check bool) {
		if !ready {
			return
		}
		seq := statusSeqRef.Current.Add(1)
		updateData(func(d *providerDialogData) { d.StatusLoading = true })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.Providers.Status(bg, &providerv1.StatusRequest{Provider: pname, Check: check})
			if statusSeqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			updateData(func(d *providerDialogData) {
				d.StatusLoading = false
				if err != nil {
					d.Status = &providerv1.StatusResponse{Error: rt.DescribeError(err).Message}
					return
				}
				d.Status = resp
			})
		}()
	}
	loadUsage := func() {
		if !ready || !prov.GetUsage() {
			return
		}
		seq := usageSeqRef.Current.Add(1)
		updateData(func(d *providerDialogData) { d.UsageLoading, d.UsageErr = true, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.Providers.Usage(bg, &providerv1.UsageRequest{Provider: pname})
			if usageSeqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			updateData(func(d *providerDialogData) {
				d.UsageLoading = false
				if err != nil {
					d.UsageErr = rt.DescribeError(err).Message
					return
				}
				d.Usage = resp.GetUsage()
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		switch tab {
		case "models":
			loadModels(false)
		case "limits":
			loadModels(false)
			loadLimits()
		case "timeouts":
			loadModels(false)
		case "status":
			loadStatus(false)
			loadUsage()
		}
		return func() {
			modelsSeqRef.Current.Add(1)
			limitsSeqRef.Current.Add(1)
			statusSeqRef.Current.Add(1)
			usageSeqRef.Current.Add(1)
		}
	}, state.On(tab, pname))

	// Follow the load job the user started, so the footer shows its progress.
	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil || data.Job.GetId() == "" {
			return nil
		}
		req := &runnerv1.JobRequest{Owner: data.Job.GetOwner(), Id: data.Job.GetId()}
		f := cli.FollowJob(p.Runtime.Ctx(), req, func(j *runnerv1.Job) {
			said := j.GetDetail()
			if said == "" {
				said = strings.TrimSpace(j.GetPhase() + " " + j.GetTitle())
			}
			updateData(func(d *providerDialogData) {
				d.Job = j
				d.Said, d.Err = said, j.GetError()
				if j.GetError() == "" && (j.GetState() == "done" || strings.Contains(strings.ToLower(said), "is loaded")) && d.LoadingModel != "" {
					next := make(map[string]bool, len(d.LoadedModels)+1)
					for k, v := range d.LoadedModels {
						next[k] = v
					}
					next[d.LoadingModel] = true
					d.LoadedModels = next
					d.LoadingModel = ""
				}
			})
		}, icebath.FollowOptions{})
		return func() { f.Stop() }
	}, state.On(p.Runtime, data.Job.GetId()))

	field := func(id, label, value string, set func(string), mask rune, submit func(), right ...element.Node) element.Node {
		row := append([]element.Node{component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        id,
						FlexGrow:  1,
						FlexBasis: style.Zero,
						MinWidth:  style.Zero,
						Material:  style.Panel,
						Elevation: style.Flat,
						Disabled:  data.Busy,
					},
					Value: state.Bind(value, set),
				},
				OnSubmit: func(string) { submit() },
			},
			Mask: mask,
		})}, right...)
		return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary}),
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center}, row...),
		)
	}
	toggle := func(id string, on bool, set func(bool)) element.Node {
		return component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: id, Disabled: data.Busy},
				Value: state.Bind(on, set),
			},
		})
	}
	modelChoices := func(first string) []component.Choice[string] {
		out := []component.Choice[string]{}
		if first != "" {
			out = append(out, component.Choice[string]{Item: component.Item{Label: first}, Value: ""})
		}
		for _, id := range data.Models.GetModels() {
			out = append(out, component.Choice[string]{Item: component.Item{Label: id}, Value: id})
		}
		return out
	}
	modelSelect := func(id, value string, choices []component.Choice[string], allowCustom bool, set func(string)) element.Node {
		if value != "" && !slices.ContainsFunc(choices, func(ch component.Choice[string]) bool { return ch.Value == value }) {
			choices = append(choices, component.Choice[string]{Item: component.Item{Label: value}, Value: value})
		}
		filterPlaceholder := "Filter models..."
		var onCustom func(string)
		if allowCustom {
			filterPlaceholder = "Filter or enter a model ID..."
			onCustom = func(q string) {
				if v := strings.TrimSpace(q); v != "" {
					set(v)
				}
			}
		}
		return kit.MarkTall(component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: id, Width: style.Cells(34), Disabled: data.Busy},
				Value: state.Bind(value, set),
			},
			Choices: component.Choices[string]{
				Options:  choices,
				Filter:   component.Filter{Show: true, Placeholder: filterPlaceholder},
				OnCustom: onCustom,
			},
			Placeholder: "Select a model",
		}))
	}
	quiet := func(s string) element.Node {
		return component.Text(s, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord})
	}

	var body []element.Node
	var actions []element.Node
	subtitle := prov.GetStanding()

	switch {
	case override != nil:
		ov := override
		setVal := func(key, val string) {
			if data.Err != "" {
				updateData(func(d *providerDialogData) { d.Err = "" })
			}
			next := *ov
			next.Vals = make(map[string]string, len(ov.Vals)+1)
			for k, v := range ov.Vals {
				next.Vals[k] = v
			}
			next.Vals[key] = val
			setOverride(&next)
		}
		first := "All models"
		if ov.Timeouts {
			first = ""
		}
		var modelCtl element.Node
		if ov.New {
			modelCtl = modelSelect("provcfg-ov-model", ov.Model, modelChoices(first), true, func(id string) {
				if data.Err != "" {
					updateData(func(d *providerDialogData) { d.Err = "" })
				}
				next := *ov
				next.Model = id
				setOverride(&next)
			})
		} else {
			lbl := ov.Model
			if lbl == "" {
				lbl = first
			}
			modelCtl = component.Text(lbl, style.Style{FG: t.FG, TextWrap: style.WrapTruncate})
		}
		body = append(body, kit.SettingRow(t, "Model", "", "", modelCtl, false))

		textCtl := func(key, placeholder string, width int) element.Node {
			return kit.MarkTall(component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "provcfg-ov-" + key, Width: style.Cells(width), Material: style.Panel, Elevation: style.Flat, Disabled: data.Busy},
						Value: state.Bind(ov.Vals[key], func(v string) { setVal(key, v) }),
					},
					Placeholder: placeholder,
				},
			}))
		}

		save := func() {}
		if ov.Timeouts {
			body = append(body,
				kit.Hairline(t, 1),
				kit.SettingRow(t, "Request timeout", "seconds", "Longest time one request may take.", textCtl("request", "Default", 14), false),
				kit.Hairline(t, 1),
				kit.SettingRow(t, "Idle timeout", "seconds", "Longest time a stream may stay silent.", textCtl("idle", "Default", 14), false),
			)
			save = func() {
				if ov.Model == "" {
					updateData(func(d *providerDialogData) { d.Err = "Select a model." })
					return
				}
				var secs [2]float64
				for i, key := range []string{"request", "idle"} {
					raw := strings.TrimSpace(ov.Vals[key])
					if raw == "" {
						continue
					}
					n, err := strconv.ParseFloat(raw, 64)
					if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
						updateData(func(d *providerDialogData) { d.Err = "Timeouts must be 0 or a positive number of seconds." })
						return
					}
					secs[i] = n
				}
				run(func(bg context.Context) (string, error) {
					resp, err := svcs.Providers.SetModelTimeouts(bg, &providerv1.SetModelTimeoutsRequest{
						Provider: pname,
						Model:    ov.Model,
						Timeout:  &providerv1.ModelTimeout{TimeoutSeconds: secs[0], StaleTimeoutSeconds: secs[1]},
					})
					if err != nil {
						return "", err
					}
					setOverride(nil)
					p.OnChanged(pname, resp.GetProvider())
					return "Saved timeouts for " + ov.Model, nil
				})
			}
		} else {
			for _, f := range data.Limits.GetFields() {
				key := f.GetName()
				var ctl element.Node
				switch f.GetKind() {
				case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE, providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TEXT:
					opts := []component.Choice[string]{{Item: component.Item{Label: "Auto"}, Value: ""}}
					if f.GetKind() == providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE {
						opts = append(opts,
							component.Choice[string]{Item: component.Item{Label: "On"}, Value: "on"},
							component.Choice[string]{Item: component.Item{Label: "Off"}, Value: "off"},
						)
					}
					for _, ch := range f.GetChoices() {
						opts = append(opts, component.Choice[string]{Item: component.Item{Label: ch}, Value: ch})
					}
					ctl = kit.MarkTall(component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: "provcfg-ov-" + key, Width: style.Cells(26), Disabled: data.Busy},
							Value: state.Bind(ov.Vals[key], func(v string) { setVal(key, v) }),
						},
						Choices: component.Choices[string]{Options: opts},
					}))
				case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOKENS:
					ctl = textCtl(key, "Auto", 26)
				case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_LIST:
					ctl = kit.MarkTall(kit.AutoTextArea(kit.AutoTextAreaProps{
						ID:          "provcfg-ov-" + key,
						Value:       state.Bind(ov.Vals[key], func(v string) { setVal(key, v) }),
						Placeholder: "Comma separated",
						MinRows:     1,
						MaxRows:     4,
						Disabled:    data.Busy,
						InModal:     true,
						Width:       style.Cells(30),
					}))
				default:
					continue
				}
				body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, f.GetTitle(), "", modelsCleanLimitAbout(f.GetAbout()), ctl, false))
			}
			save = func() {
				limit, err := limitFromForm(data.Limits.GetFields(), ov.Vals)
				if err != nil {
					updateData(func(d *providerDialogData) { d.Err = err.Error() })
					return
				}
				limit.Provider, limit.Model = pname, ov.Model
				run(func(bg context.Context) (string, error) {
					resp, err := svcs.Providers.SetLimit(bg, &providerv1.SetLimitRequest{Limit: limit})
					if err != nil {
						return "", err
					}
					setOverride(nil)
					loadLimits()
					p.OnChanged(pname, nil)
					target := resp.GetLimit().GetModel()
					if target == "" {
						target = title
					}
					return "Saved overrides for " + target, nil
				})
			}
		}
		actions = append(actions, kit.SecondaryBtn("provcfg-ov-cancel", "Cancel", style.ToneAuto, func() {
			setOverride(nil)
			updateData(func(d *providerDialogData) { d.Err = "" })
		}))
		if !data.Busy {
			actions = append(actions, kit.PrimaryBtn("provcfg-ov-save", "Save", style.Primary, save))
		}

	case tab == "models":
		selectedModels := slices.DeleteFunc(slices.Clone(prov.GetModels()), func(m string) bool { return m == "@none" })
		body = append(body, kit.SettingRow(t, "Default model", "", "Used when no model is selected.",
			modelSelect("provcfg-default", prov.GetDefaultModel(), modelChoices("Automatic"), false, func(id string) {
				run(func(bg context.Context) (string, error) {
					resp, err := svcs.Providers.SetDefaultModel(bg, &providerv1.SetDefaultModelRequest{Provider: pname, Model: id})
					if err != nil {
						return "", err
					}
					p.OnChanged(pname, resp.GetProvider())
					if id == "" {
						return "Default model cleared", nil
					}
					return "Default model: " + id, nil
				})
			}), false))

		setModels := func(req *providerv1.SetModelsRequest) {
			req.Provider = pname
			run(func(bg context.Context) (string, error) {
				resp, err := svcs.Providers.SetModels(bg, req)
				if err != nil {
					return "", err
				}
				p.OnChanged(pname, resp.GetProvider())
				return "", nil
			})
		}
		// An empty selection offers every listed model.
		withHidden := func(ids []string) []string {
			if prov.GetHidden() {
				return append([]string{"@none"}, ids...)
			}
			return ids
		}

		all := slices.Clone(data.Models.GetModels())
		for _, m := range selectedModels {
			if !slices.Contains(all, m) {
				all = append(all, m)
			}
		}
		headRight := []element.Node{}
		if data.ModelsLoading {
			headRight = append(headRight, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
		}
		if data.Job != nil && data.Job.GetState() == "running" && data.Job.GetStoppable() && svcs != nil && svcs.Runner != nil {
			jobOwner, jobID := data.Job.GetOwner(), data.Job.GetId()
			headRight = append(headRight, kit.SecondaryBtn("provcfg-load-stop", "Stop load", style.Danger, func() {
				run(func(bg context.Context) (string, error) {
					resp, err := svcs.Runner.StopJob(bg, &runnerv1.StopJobRequest{Owner: jobOwner, Id: jobID})
					if err != nil {
						return "", err
					}
					return resp.GetDone(), nil
				})
			}))
		}
		if len(selectedModels) > 0 {
			headRight = append(headRight, kit.SecondaryBtn("provcfg-models-all", "Offer all", style.ToneAuto, func() {
				setModels(&providerv1.SetModelsRequest{Models: withHidden(nil)})
			}))
		}
		headRight = append(headRight, kit.SecondaryBtn("provcfg-models-refresh", "Refresh", style.ToneAuto, func() { loadModels(true) }))
		count := fmt.Sprintf("All %s", kit.Plural(len(all), "model", "models"))
		if len(selectedModels) > 0 {
			count = fmt.Sprintf("%d of %s", len(selectedModels), kit.Plural(len(all), "model", "models"))
		}
		body = append(body, kit.ListRow(t, "Offered models", count, "", headRight...))
		if lim := data.Models.GetAccountLimitedUntil(); lim != nil && lim.AsTime().After(time.Now()) {
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, "All accounts rate-limited until "+lim.AsTime().Local().Format("Jan 2 15:04")))
		}
		if data.Models.GetFallback() {
			body = append(body, quiet("Showing fallback model list (live discovery unavailable)."))
		}
		if reason := data.Models.GetUnlisted(); reason != "" {
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, reason))
		}
		if len(all) > 8 {
			body = append(body, component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "provcfg-models-filter", Width: style.Full, Material: style.Panel, Elevation: style.Flat},
						Value: state.Bind(modelFilter, setModelFilter),
					},
					Placeholder: "Filter models...",
				},
				Prefix: "⌕ ",
			}))
		}
		details := map[string]*providerv1.Model{}
		for _, m := range data.Models.GetDetails() {
			details[m.GetId()] = m
		}
		q := strings.ToLower(strings.TrimSpace(modelFilter))
		var rows []element.Node
		matched := 0
		for _, id := range all {
			mdl := id
			info := details[mdl]
			if q != "" && !strings.Contains(strings.ToLower(mdl+" "+info.GetTitle()+" "+info.GetCanonical()+" "+info.GetDescription()), q) {
				continue
			}
			if matched++; matched > providerModelRows {
				continue
			}
			on := len(selectedModels) == 0 || slices.Contains(selectedModels, mdl)
			var meta []string
			if n := info.GetNote(); n != "" {
				meta = append(meta, n)
			}
			if info.GetDeprecated() {
				meta = append(meta, "deprecated")
			}
			if info.GetTrains() {
				meta = append(meta, "may train")
			}
			if info.GetLimitedUntil() != nil && info.GetLimitedUntil().AsTime().After(time.Now()) {
				meta = append(meta, "limited until "+info.GetLimitedUntil().AsTime().Local().Format("15:04"))
			}
			if info.GetContext() > 0 {
				meta = append(meta, fmt.Sprintf("%dK ctx", info.GetContext()/1000))
			}
			if info.GetMaxOutput() > 0 {
				meta = append(meta, fmt.Sprintf("%dK out", info.GetMaxOutput()/1000))
			}
			if info.GetInputPrice() != "" && info.GetOutputPrice() != "" {
				pStr := "$" + info.GetInputPrice() + "/$" + info.GetOutputPrice()
				if cr := info.GetCacheReadPrice(); cr != "" {
					pStr += " (cache $" + cr + ")"
				}
				meta = append(meta, pStr)
			}
			if ab := strings.TrimSpace(info.GetAbilities()); ab != "" {
				meta = append(meta, ab)
			}
			if len(info.GetEfforts()) > 0 {
				meta = append(meta, "effort: "+strings.Join(info.GetEfforts(), "/"))
			}
			if len(info.GetSpeeds()) > 0 {
				meta = append(meta, "speed: "+strings.Join(info.GetSpeeds(), "/"))
			}
			if can := strings.TrimSpace(info.GetCanonical()); can != "" && can != mdl {
				meta = append(meta, "-> "+can)
			}
			tooltip := strings.TrimSpace(info.GetDescription())
			topRow := []element.Node{
				component.Checkbox(component.ToggleProps{Field: component.Field[bool]{
					Props: component.Props{ID: "provcfg-model-" + mdl, Label: mdl, Tooltip: tooltip, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Disabled: data.Busy},
					Value: state.Bind(on, func(next bool) {
						switch {
						case next:
							setModels(&providerv1.SetModelsRequest{Add: []string{mdl}})
						case len(selectedModels) == 1 || len(all) == 1:
							updateData(func(d *providerDialogData) { d.Err, d.Said = "At least one model must be offered.", "" })
						case len(selectedModels) > 0:
							setModels(&providerv1.SetModelsRequest{Remove: []string{mdl}})
						default:
							rest := slices.DeleteFunc(slices.Clone(all), func(m string) bool { return m == mdl })
							setModels(&providerv1.SetModelsRequest{Models: withHidden(rest)})
						}
					}),
				}}),
			}
			row := topRow
			if prov.GetLoads() {
				isLoaded := data.LoadedModels[mdl] || strings.Contains(strings.ToLower(info.GetNote()), "loaded")
				if isLoaded {
					row = append(row,
						kit.StatusDot(t.Success, t.Success, "loaded"),
						modelsCompactBtn("provcfg-unload-"+mdl, "Unload", t.Primary, data.Busy, func() {
							run(func(bg context.Context) (string, error) {
								resp, err := svcs.Providers.Unload(bg, &providerv1.UnloadRequest{Provider: pname, Model: mdl})
								if err == nil {
									updateData(func(d *providerDialogData) {
										if d.LoadedModels != nil {
											next := make(map[string]bool, len(d.LoadedModels))
											for k, v := range d.LoadedModels {
												if k != mdl {
													next[k] = v
												}
											}
											d.LoadedModels = next
										}
									})
								}
								return resp.GetSaid(), err
							})
						}),
					)
				} else {
					row = append(row,
						modelsCompactBtn("provcfg-load-"+mdl, "Load", t.Primary, data.Busy, func() {
							run(func(bg context.Context) (string, error) {
								resp, err := svcs.Providers.Load(bg, &providerv1.LoadRequest{Provider: pname, Model: mdl})
								if err != nil {
									return "", err
								}
								updateData(func(d *providerDialogData) {
									d.LoadingModel = mdl
									d.Job = resp.GetJob()
								})
								return "Loading " + mdl, nil
							})
						}),
						modelsCompactBtn("provcfg-unload-"+mdl, "Unload", t.FGDisabled, data.Busy || !isLoaded, func() {
							run(func(bg context.Context) (string, error) {
								resp, err := svcs.Providers.Unload(bg, &providerv1.UnloadRequest{Provider: pname, Model: mdl})
								return resp.GetSaid(), err
							})
						}),
					)
				}
			}
			var itemNodes []element.Node
			itemNodes = append(itemNodes, component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, FlexShrink: style.Off}, row...))
			if len(meta) > 0 {
				itemNodes = append(itemNodes, component.Text(strings.Join(meta, " · "), style.Style{
					FG:         t.FGSecondary,
					Padding:    style.Edges{Left: 3},
					TextWrap:   style.WrapWord,
					FlexShrink: style.Off,
				}))
			}
			rows = append(rows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, itemNodes...))
		}
		if matched > providerModelRows {
			rows = append(rows, quiet(fmt.Sprintf("%d more. Use the filter to find them.", matched-providerModelRows)))
		}
		switch {
		case len(rows) > 0:
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...))
		case data.ModelsLoading:
			body = append(body, kit.LoadingRow(t, "Loading models..."))
		case q != "":
			body = append(body, quiet("No models match \""+modelFilter+"\""))
		}

	case tab == "limits":
		body = append(body, kit.ListRow(t, "Model overrides", "", "Replaces detected context size and capabilities.",
			kit.SecondaryBtn("provcfg-limit-add", "Add", style.ToneAuto, func() {
				setOverride(&providerOverride{New: true, Vals: map[string]string{}})
			})))
		if data.Limits == nil {
			body = append(body, kit.LoadingRow(t, "Loading overrides..."))
			break
		}
		found := false
		for i, l := range data.Limits.GetLimits() {
			limit := l
			if limit.GetProvider() != pname {
				continue
			}
			found = true
			label := limit.GetModel()
			if label == "" {
				label = "All models"
			}
			vals := limitToForm(data.Limits.GetFields(), limit)
			var parts []string
			for _, f := range data.Limits.GetFields() {
				if v := vals[f.GetName()]; v != "" {
					parts = append(parts, f.GetTitle()+": "+v)
				}
			}
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, label, "", strings.Join(parts, " · "),
				kit.SecondaryBtn(fmt.Sprintf("provcfg-limit-edit-%d", i), "Edit", style.ToneAuto, func() {
					setOverride(&providerOverride{Model: limit.GetModel(), Vals: vals})
				}),
				kit.SecondaryBtn(fmt.Sprintf("provcfg-limit-rm-%d", i), "Remove", style.ToneAuto, func() {
					p.OnConfirm(&confirmModelAction{
						ID:      "provcfg-limit-rm-confirm",
						Title:   "Remove overrides?",
						Message: "Removes the overrides for " + label + " on " + title + ".",
						Label:   "Remove",
						Run: func() {
							run(func(bg context.Context) (string, error) {
								if _, err := svcs.Providers.RemoveLimit(bg, &providerv1.RemoveLimitRequest{Provider: pname, Model: limit.GetModel()}); err != nil {
									return "", err
								}
								loadLimits()
								p.OnChanged(pname, nil)
								return "Removed overrides for " + label, nil
							})
						},
					})
				}),
			))
		}
		if !found {
			body = append(body, quiet("No overrides"))
		}

	case tab == "timeouts":
		body = append(body, kit.ListRow(t, "Model timeouts", "", "Override default timeouts for individual models.",
			kit.SecondaryBtn("provcfg-timeout-add", "Add", style.ToneAuto, func() {
				setOverride(&providerOverride{Timeouts: true, New: true, Vals: map[string]string{}})
			})))
		timed := make([]string, 0, len(prov.GetModelTimeouts()))
		for m := range prov.GetModelTimeouts() {
			timed = append(timed, m)
		}
		slices.Sort(timed)
		for i, m := range timed {
			mdl := m
			vals := map[string]string{}
			var parts []string
			if s := prov.GetModelTimeouts()[mdl].GetTimeoutSeconds(); s > 0 {
				vals["request"] = strconv.FormatFloat(s, 'f', -1, 64)
				parts = append(parts, "Request "+vals["request"]+"s")
			}
			if s := prov.GetModelTimeouts()[mdl].GetStaleTimeoutSeconds(); s > 0 {
				vals["idle"] = strconv.FormatFloat(s, 'f', -1, 64)
				parts = append(parts, "Idle "+vals["idle"]+"s")
			}
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, mdl, "", strings.Join(parts, " · "),
				kit.SecondaryBtn(fmt.Sprintf("provcfg-timeout-edit-%d", i), "Edit", style.ToneAuto, func() {
					setOverride(&providerOverride{Timeouts: true, Model: mdl, Vals: vals})
				}),
				kit.SecondaryBtn(fmt.Sprintf("provcfg-timeout-rm-%d", i), "Remove", style.ToneAuto, func() {
					p.OnConfirm(&confirmModelAction{
						ID:      "provcfg-timeout-rm-confirm",
						Title:   "Remove timeouts?",
						Message: "Restores the default timeouts for " + mdl + ".",
						Label:   "Remove",
						Run: func() {
							run(func(bg context.Context) (string, error) {
								resp, err := svcs.Providers.RemoveModelTimeouts(bg, &providerv1.RemoveModelTimeoutsRequest{Provider: pname, Model: mdl})
								if err != nil {
									return "", err
								}
								p.OnChanged(pname, resp.GetProvider())
								return "Removed timeouts for " + mdl, nil
							})
						},
					})
				}),
			))
		}
		if len(timed) == 0 {
			body = append(body, quiet("No model timeouts"))
		}

	case tab == "status":
		dot, meta := t.Warning, "Not connected"
		if data.Status.GetLoggedIn() {
			dot, meta = t.Success, "Connected"
		}
		acts := []element.Node{}
		if data.StatusLoading {
			acts = append(acts, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
		}
		acts = append(acts, kit.SecondaryBtn("provcfg-check", "Check", style.ToneAuto, func() {
			loadStatus(true)
			loadUsage()
		}))
		if data.Status == nil {
			body = append(body, kit.DotListRow(t, t.FGDisabled, "Authentication", "Not checked yet", "", acts...))
			break
		}
		body = append(body, kit.DotListRow(t, dot, "Authentication", meta, data.Status.GetError(), acts...))
		var facts []element.Node
		for _, d := range data.Status.GetDetails() {
			facts = append(facts, component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Text(d.GetName(), style.Style{FG: t.FGSecondary, Width: style.Cells(18), TextWrap: style.WrapWord, FlexShrink: style.Off}),
				component.Text(d.GetValue(), style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			))
		}
		if len(facts) > 0 {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, facts...))
		}
		if prov.GetUsage() {
			use := data.Usage
			usageMeta := strings.TrimSpace(use.GetPlan())
			if use.GetFetched() != nil {
				ft := "Updated " + use.GetFetched().AsTime().Local().Format("Jan 2 15:04")
				if usageMeta != "" {
					usageMeta += " · " + ft
				} else {
					usageMeta = ft
				}
			}
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "Account usage", usageMeta, use.GetTitle()))
			switch {
			case use == nil && data.UsageLoading:
				body = append(body, kit.LoadingRow(t, "Loading usage..."))
			case data.UsageErr != "":
				body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, data.UsageErr))
			case use == nil:
				body = append(body, quiet("No usage reported"))
			case use.GetUnavailable() != "":
				body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, use.GetUnavailable()))
			}
			for _, w := range use.GetWindows() {
				label := w.GetLabel()
				if w.GetModel() {
					label += " (model-specific)"
				}
				if w.GetDetail() != "" {
					label += " · " + w.GetDetail()
				}
				if w.GetResets() != nil {
					label += " · resets " + w.GetResets().AsTime().Local().Format("Jan 2 15:04")
				}
				if w.Used == nil {
					body = append(body, quiet(label))
					continue
				}
				if !use.GetBars() {
					body = append(body, quiet(fmt.Sprintf("%s · %.0f%% used", label, w.GetUsed())))
					continue
				}
				body = append(body, component.Progress(component.ProgressProps{
					Props:       component.Props{Width: style.Full, Label: label},
					Value:       min(w.GetUsed(), 100) / 100,
					ShowPercent: true,
				}))
			}
			for _, line := range use.GetDetails() {
				body = append(body, quiet(line))
			}
		}

	default:
		saveName := func() {
			run(func(bg context.Context) (string, error) {
				resp, err := svcs.Providers.Rename(bg, &providerv1.RenameRequest{Provider: pname, Title: strings.TrimSpace(name)})
				if err != nil {
					return "", err
				}
				setName(resp.GetProvider().GetDisplayName())
				p.OnChanged(pname, resp.GetProvider())
				return "Renamed to " + resp.GetProvider().GetDisplayName(), nil
			})
		}
		saveAddress := func(key *string) {
			setNewKey("")
			run(func(bg context.Context) (string, error) {
				resp, err := svcs.Providers.SetAddress(bg, &providerv1.SetAddressRequest{Provider: pname, Address: strings.TrimSpace(address), Key: key})
				if err != nil {
					return "", err
				}
				if resp.GetNeedsKey() {
					updateData(func(d *providerDialogData) { d.NeedsKey = resp })
					return "", nil
				}
				updateData(func(d *providerDialogData) { d.NeedsKey = nil })
				setAddress(resp.GetProvider().GetBaseUrl())
				p.OnChanged(pname, resp.GetProvider())
				return resp.GetSaid(), nil
			})
		}
		body = append(body,
			field("provcfg-name", "Name", name, setName, 0, saveName, kit.SecondaryBtn("provcfg-name-save", "Rename", style.ToneAuto, saveName)),
			field("provcfg-address", "Base URL", address, func(v string) {
				setAddress(v)
				if data.NeedsKey != nil {
					setNewKey("")
					updateData(func(d *providerDialogData) { d.NeedsKey = nil })
				}
			}, 0, func() { saveAddress(nil) }, kit.SecondaryBtn("provcfg-address-save", "Save", style.ToneAuto, func() { saveAddress(nil) })),
		)
		if need := data.NeedsKey; need != nil {
			// The server drops every credential saved for the old address, so ask before other accounts are lost.
			replaceKey := func(key string) {
				p.OnConfirm(&confirmModelAction{
					ID:      "provcfg-address-confirm",
					Title:   "Change address?",
					Message: "This removes every credential saved for " + need.GetFrom() + ".",
					Label:   "Change",
					Run:     func() { saveAddress(&key) },
				})
			}
			saveKey := func() {
				key := strings.TrimSpace(newKey)
				switch {
				case key == "":
					updateData(func(d *providerDialogData) { d.Err = "API key is required." })
				case len(prov.GetAccounts()) > 1:
					replaceKey(key)
				default:
					saveAddress(&key)
				}
			}
			body = append(body,
				kit.TintPanel(t, style.Warning, 2, 0, component.Text(need.GetSaid(), style.Style{FG: t.Warning, TextWrap: style.WrapWord})),
				field("provcfg-address-key", "New API key", newKey, func(v string) {
					if data.Err != "" {
						updateData(func(d *providerDialogData) { d.Err = "" })
					}
					setNewKey(v)
				}, '•', saveKey,
					kit.SecondaryBtn("provcfg-address-nokey", "No key", style.ToneAuto, func() { replaceKey("") }),
					kit.PrimaryBtn("provcfg-address-key-save", "Save", style.Primary, saveKey),
				),
			)
		}
		body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Show in model picker", "", "Lists this provider's models when choosing a model.",
			toggle("provcfg-offered", !prov.GetHidden(), func(on bool) {
				run(func(bg context.Context) (string, error) {
					resp, err := svcs.Providers.SetOffered(bg, &providerv1.SetOfferedRequest{Provider: pname, On: on})
					if err != nil {
						return "", err
					}
					p.OnChanged(pname, nil)
					return resp.GetSaid(), nil
				})
			}), false))

		sources := slices.Clone(prov.GetIgnored())
		if src := prov.GetOutsideSource(); src != "" && !slices.Contains(sources, src) {
			sources = append([]string{src}, sources...)
		}
		for i, s := range sources {
			src := s
			body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Detected credential", src, "Uses a credential stored outside this profile.",
				toggle(fmt.Sprintf("provcfg-outside-%d", i), !slices.Contains(prov.GetIgnored(), src), func(on bool) {
					run(func(bg context.Context) (string, error) {
						resp, err := svcs.Providers.SetOutside(bg, &providerv1.SetOutsideRequest{Provider: pname, Source: src, On: on})
						if err != nil {
							return "", err
						}
						p.OnChanged(pname, nil)
						return resp.GetSaid(), nil
					})
				}), false))
		}

		if len(prov.GetAccounts()) > 1 {
			// A pinned account is chosen with Use on its row, so no strategy option is highlighted.
			order := "@sequential"
			switch data.AccountOrder {
			case "@sequential", "@rotate", "@round_robin", "@random":
				order = data.AccountOrder
			default:
				if prov.GetRotate() {
					order = "@rotate"
				} else if prov.GetPinned() {
					order = ""
				}
			}
			body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Account order", "", "Rotate switches on limits; round robin alternates each request.",
				kit.SegmentedBar("provcfg-order", []kit.SegmentOption{
					{ID: "provcfg-order-sequential", Label: "In order", Value: "@sequential"},
					{ID: "provcfg-order-rotate", Label: "Rotate", Value: "@rotate"},
					{ID: "provcfg-order-round-robin", Label: "Round robin", Value: "@round_robin"},
					{ID: "provcfg-order-random", Label: "Random", Value: "@random"},
				}, order, func(way string) {
					run(func(bg context.Context) (string, error) {
						if _, err := svcs.Providers.UseAccount(bg, &providerv1.UseAccountRequest{Provider: pname, Account: way}); err != nil {
							return "", err
						}
						updateData(func(d *providerDialogData) { d.AccountOrder = way })
						p.OnChanged(pname, nil)
						return "", nil
					})
				}), false))
		}
		if len(prov.GetAccounts()) > 0 {
			policy := strings.ToLower(prov.GetOnExhausted())
			if policy == "" {
				policy = "fail"
			}
			body = append(body,
				kit.Hairline(t, 1),
				kit.SettingRow(t, "When rate-limited", "", "What to do when the pinned account reaches its limit.",
					kit.SegmentedBar("provcfg-exhausted", []kit.SegmentOption{
						{Label: "Stop", Value: "fail"},
						{Label: "Switch account", Value: "rotate"},
					}, policy, func(next string) {
						run(func(bg context.Context) (string, error) {
							resp, err := svcs.Providers.SetOnExhausted(bg, &providerv1.SetOnExhaustedRequest{Provider: pname, Policy: next})
							if err != nil {
								return "", err
							}
							p.OnChanged(pname, resp.GetProvider())
							return "", nil
						})
					}), false),
				kit.Hairline(t, 1),
				kit.SettingRow(t, "Rate limits", "", "Clears recorded limits and failures for every account.",
					kit.SecondaryBtn("provcfg-reset", "Clear", style.ToneAuto, func() {
						run(func(bg context.Context) (string, error) {
							resp, err := svcs.Providers.Reset(bg, &providerv1.ResetRequest{Provider: pname})
							if err != nil {
								return "", err
							}
							p.OnChanged(pname, nil)
							if resp.GetCleared() == 0 {
								return "No limits to clear", nil
							}
							return "Cleared limits on " + kit.Plural(int(resp.GetCleared()), "account", "accounts"), nil
						})
					}), false),
			)
		}
		if len(prov.GetAccounts()) > 0 || prov.GetOutsideUsed() {
			body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Sign out", "", "Removes all accounts and stops using detected credentials.",
				kit.SecondaryBtn("provcfg-signout", "Sign out", style.Danger, func() {
					p.OnConfirm(&confirmModelAction{
						ID:      "provcfg-signout-confirm",
						Title:   "Sign out of " + title + "?",
						Message: "Removes all saved accounts for " + title + " and clears it as the primary provider.",
						Label:   "Sign out",
						Run: func() {
							run(func(bg context.Context) (string, error) {
								resp, err := svcs.Providers.SignOut(bg, &providerv1.SignOutRequest{Provider: pname, All: true})
								if err != nil {
									return "", err
								}
								p.OnChanged(pname, nil)
								return resp.GetSaid(), nil
							})
						},
					})
				}), false))
		}
	}

	var footer element.Node
	if data.Err != "" {
		footer = component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, kit.StatusRow(t.Danger, t.Danger, data.Err))
	} else if data.Said != "" {
		footer = component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, kit.StatusRow(t.Success, t.FGSecondary, data.Said))
	}
	var subHeader element.Node
	dlgTitle := title
	if override == nil {
		subHeader = kit.SegmentedBar("provcfg-tab", []kit.SegmentOption{
			{Label: "General", Value: "general"},
			{Label: "Models", Value: "models"},
			{Label: "Overrides", Value: "limits"},
			{Label: "Timeouts", Value: "timeouts"},
			{Label: "Status", Value: "status"},
		}, tab, func(next string) {
			updateData(func(d *providerDialogData) { d.Err, d.Said = "", "" })
			setTab(next)
		})
		actions = append(actions, kit.SecondaryBtn("provcfg-close", "Close", style.ToneAuto, p.OnClose))
	} else {
		subtitle = ""
		dlgTitle = "Model overrides · " + title
		if override.Timeouts {
			dlgTitle = "Model timeouts · " + title
		}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "models-provider-dialog",
		Key:        "provdlg-" + pname,
		Title:      dlgTitle,
		Subtitle:   subtitle,
		SubHeader:  subHeader,
		MaxWidth:   78,
		OnClose:    p.OnClose,
		FooterLeft: footer,
		Actions:    actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// limitToForm reads the override fields the server lists into form values.
func limitToForm(fields []*providerv1.LimitField, limit *providerv1.Limit) map[string]string {
	vals := map[string]string{}
	msg := limit.ProtoReflect()
	for _, f := range fields {
		fd := msg.Descriptor().Fields().ByName(protoreflect.Name(f.GetName()))
		if fd == nil || !msg.Has(fd) {
			continue
		}
		v := msg.Get(fd)
		switch f.GetKind() {
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE:
			vals[f.GetName()] = "off"
			if v.Bool() {
				vals[f.GetName()] = "on"
			}
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOKENS:
			vals[f.GetName()] = strconv.FormatInt(v.Int(), 10)
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TEXT:
			vals[f.GetName()] = v.String()
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_LIST:
			items := make([]string, 0, v.List().Len())
			for i := range v.List().Len() {
				items = append(items, v.List().Get(i).String())
			}
			vals[f.GetName()] = strings.Join(items, ", ")
		}
	}
	return vals
}

// limitFromForm builds the override message from form values; empty values stay unset.
func limitFromForm(fields []*providerv1.LimitField, vals map[string]string) (*providerv1.Limit, error) {
	limit := &providerv1.Limit{}
	msg := limit.ProtoReflect()
	for _, f := range fields {
		raw := strings.TrimSpace(vals[f.GetName()])
		fd := msg.Descriptor().Fields().ByName(protoreflect.Name(f.GetName()))
		if raw == "" || fd == nil {
			continue
		}
		switch f.GetKind() {
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE:
			msg.Set(fd, protoreflect.ValueOfBool(raw == "on"))
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOKENS:
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%s must be 0 or a positive whole number.", f.GetTitle())
			}
			msg.Set(fd, protoreflect.ValueOfInt64(n))
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TEXT:
			msg.Set(fd, protoreflect.ValueOfString(raw))
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_LIST:
			list := msg.Mutable(fd).List()
			for _, item := range strings.Split(raw, ",") {
				if item = strings.TrimSpace(item); item != "" {
					list.Append(protoreflect.ValueOfString(item))
				}
			}
		}
	}
	return limit, nil
}

// renderRetiredModel shows one setting that holds a retired model with its suggested replacements.
func renderRetiredModel(t style.Theme, p ModelsViewProps, data modelsData, i int, rm *providerv1.RetiredModel, reload func()) element.Node {
	svcs := p.Runtime.Services()
	replaceWith := func(to string) func() {
		return func() {
			if svcs == nil || svcs.Providers == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
				defer cancel()
				resp, err := svcs.Providers.MoveRetired(bg, &providerv1.MoveRetiredRequest{Key: rm.GetKey(), Model: rm.GetModel(), To: to})
				if p.OnNotice != nil {
					if err != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else {
						p.OnNotice(resp.GetSaid())
					}
				}
				if err == nil {
					p.Runtime.RefreshProviders()
					reload()
				}
			}()
		}
	}
	models := rm.GetSuggestions()
	if len(models) == 0 {
		models = data.ProviderModels[rm.GetProvider()].GetModels()
	}
	for _, pr := range data.Providers.GetProviders() {
		if len(models) == 0 && pr.GetName() == rm.GetProvider() {
			models = pr.GetModels()
		}
	}
	var opts []kit.SplitOption
	for _, m := range models {
		if m != rm.GetModel() && len(opts) < 12 {
			opts = append(opts, kit.SplitOption{ID: m, Label: "Use " + m, Run: replaceWith(m)})
		}
	}
	dot := t.Warning
	if rm.GetGone() {
		dot = t.Danger
	}
	var right []element.Node
	if len(opts) > 0 {
		right = append(right, kit.SplitButton(kit.SplitButtonProps{
			ID:        fmt.Sprintf("retired-%d", i),
			Label:     "Use " + opts[0].ID,
			OnDefault: opts[0].Run,
			Options:   opts,
		}))
	}
	meta := rm.GetProviderTitle() + " · " + rm.GetWhere()
	if rm.GetNamed() {
		meta += " · provider recommendation"
	}
	return kit.DotListRow(t, dot, rm.GetModel(), meta, modelsCleanRetiredText(rm), right...)
}

func modelsCleanLimitAbout(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.EqualFold(s, "Largest prompt the model takes, in tokens. Zero reads it from the provider.") {
		return "Max prompt tokens (0 uses provider default)."
	}
	s = strings.ReplaceAll(s, "Zero reads it from the provider.", "(0 uses provider default).")
	return s
}

func modelsCleanRetiredText(rm *providerv1.RetiredModel) string {
	raw := strings.TrimSpace(rm.GetText())
	if raw == "" {
		return ""
	}
	if rm.GetGone() && strings.Contains(raw, "which Model of Agent uses") {
		return fmt.Sprintf("Agent default model: %s rejected %s (model not found).", rm.GetProviderTitle(), rm.GetModel())
	}
	return strings.ReplaceAll(raw, "Model of Agent", "Agent default model")
}
