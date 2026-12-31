package views

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	proxyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/proxy/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type connectTarget struct {
	Provider     string // non-empty when adding credentials to an existing provider
	Spec         string // non-empty when adding a new provider kind
	DisplayName  string
	Mode         string // "key", "token", "env", "address"
	DefaultEnv   string
	NeedsAddress bool
	DefaultURL   string
}

type guardPending struct {
	Provider string
	Model    string
	Title    string
	Resp     *providerv1.GuardResponse
}

type confirmModelAction struct {
	ID      string
	Title   string
	Message string
	Label   string
	Run     func()
}

type modelsTreeNode struct {
	Key      string
	Label    string
	IsFolder bool
	Children []modelsTreeNode
}

type modelsData struct {
	Rev              uint64
	ProvidersLoading bool
	SpecsLoading     bool
	LocalLoading     bool
	CatalogLoading   bool
	Providers        *providerv1.ListResponse
	ProviderModels   map[string]*providerv1.ModelsResponse
	Specs            []*providerv1.Spec
	SignInMethods    map[string][]*signinv1.Method // key: "<kind>:<name>"
	ProxyStatus      *proxyv1.StatusResponse
	Local            *llamacppv1.OverviewResponse
	Catalog          []*llamacppv1.Fit
	Err              string
}

// ModelsViewProps configures the Models & Local Inference Archetype A workbench.
type ModelsViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	NavSeq     uint64
	RefreshRev int
	OnSignIn   func(engines.SignInRequest)
	OnNotice   func(string)
}

// ModelsView renders Providers, Accounts, Routing, and Local Inference (llama.cpp) in one uniform workbench.
var ModelsView = component.New(func(c *state.Ctx, p ModelsViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(modelsData{
		ProvidersLoading: true,
		SpecsLoading:     true,
		LocalLoading:     true,
		CatalogLoading:   true,
		ProviderModels:   map[string]*providerv1.ModelsResponse{},
	}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	resolveTab := func(sec string) string {
		switch sec {
		case "llamacpp", "local", "runtime":
			return "llamacpp"
		case "catalog", "model-catalog":
			return "catalog"
		default:
			return "providers"
		}
	}
	initTab := resolveTab(p.InitialSec)
	selected, setSelected := state.UseState(c, initTab)
	expanded, setExpanded := state.UseState(c, []string{"grp:remote", "grp:local"})
	specFilter, setSpecFilter := state.UseState(c, "")
	localFilter, setLocalFilter := state.UseState(c, "")
	expandedProvs, setExpandedProvs := state.UseState(c, map[string]bool{})

	// Modals: Direct credential / address connect, Model guard confirmation, Destructive confirm
	connectDlg, setConnectDlg := state.UseState[*connectTarget](c, nil)
	credSecret, setCredSecret := state.UseState(c, "")
	credURL, setCredURL := state.UseState(c, "")
	credTitle, setCredTitle := state.UseState(c, "")
	credBusy, setCredBusy := state.UseState(c, false)
	credErr, setCredErr := state.UseState(c, "")
	guardDlg, setGuardDlg := state.UseState[*guardPending](c, nil)
	confirmDlg, setConfirmDlg := state.UseState[*confirmModelAction](c, nil)

	openConnect := func(tgt connectTarget) {
		setCredSecret("")
		if tgt.Mode == "env" && tgt.DefaultEnv != "" {
			setCredSecret(tgt.DefaultEnv)
		}
		setCredURL(tgt.DefaultURL)
		setCredTitle("")
		setCredBusy(false)
		setCredErr("")
		cp := tgt
		setConnectDlg(&cp)
	}

	updateData := func(fn func(*modelsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reloadProviders := func() {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *modelsData) {
				d.ProvidersLoading = false
				d.SpecsLoading = false
			})
			return
		}
		updateData(func(d *modelsData) {
			d.ProvidersLoading = true
			d.SpecsLoading = true
			d.Err = ""
		})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()

			var wg sync.WaitGroup

			// 1. Configured providers + live cached model lists for every provider
			if svcs.Providers != nil {
				wg.Add(2)
				go func() {
					defer wg.Done()
					provs, err := svcs.Providers.List(bg, &providerv1.ListRequest{})
					if err != nil {
						updateData(func(d *modelsData) {
							d.ProvidersLoading = false
							d.Err = rt.DescribeError(err).Message
						})
						return
					}
					updateData(func(d *modelsData) {
						d.Providers = provs
						d.ProvidersLoading = false
					})
					// Fetch cached model lists for each enabled provider in parallel so cards show real advertised models!
					var mwg sync.WaitGroup
					for _, pr := range provs.GetProviders() {
						if pr == nil || pr.GetDisabled() || pr.GetName() == "" {
							continue
						}
						pname := pr.GetName()
						mwg.Add(1)
						go func() {
							defer mwg.Done()
							mCtx, mCancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer mCancel()
							mResp, mErr := svcs.Providers.Models(mCtx, &providerv1.ModelsRequest{
								Provider: pname,
								Cached:   true,
							})
							if mErr != nil || mResp == nil {
								return
							}
							updateData(func(d *modelsData) {
								next := make(map[string]*providerv1.ModelsResponse, len(d.ProviderModels)+1)
								for k, v := range d.ProviderModels {
									next[k] = v
								}
								next[pname] = mResp
								d.ProviderModels = next
							})
						}()
					}
					mwg.Wait()
				}()

				go func() {
					defer wg.Done()
					sr, err := svcs.Providers.Specs(bg, &providerv1.SpecsRequest{})
					updateData(func(d *modelsData) {
						d.SpecsLoading = false
						if err != nil {
							if d.Err == "" {
								d.Err = rt.DescribeError(err).Message
							}
						} else {
							d.Specs = sr.GetSpecs()
						}
					})
				}()
			} else {
				updateData(func(d *modelsData) {
					d.ProvidersLoading = false
					d.SpecsLoading = false
				})
			}

			// 2. SignIn methods
			if svcs.SignIn != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if siResp, err := svcs.SignIn.List(bg, &signinv1.ListRequest{}); err == nil && siResp != nil {
						methods := make(map[string][]*signinv1.Method)
						for _, si := range siResp.GetSignIns() {
							sub := si.GetSubject()
							if sub == nil || sub.GetKind() == "" || sub.GetName() == "" {
								continue
							}
							methods[sub.GetKind()+":"+sub.GetName()] = si.GetMethods()
						}
						updateData(func(d *modelsData) { d.SignInMethods = methods })
					}
				}()
			}

			// 3. Sign-in proxy status
			if svcs.SignInProxy != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if px, err := svcs.SignInProxy.Status(bg, &proxyv1.StatusRequest{}); err == nil && px != nil {
						updateData(func(d *modelsData) { d.ProxyStatus = px })
					}
				}()
			}

			wg.Wait()
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reloadProviders()
		return nil
	}, state.On(p.Runtime, p.RefreshRev, shellSnap.Profile))

	// Decoupled streaming WatchOverview + WatchCatalog for Local models (never blocked by a 20s timeout!).
	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			updateData(func(d *modelsData) {
				d.LocalLoading = false
				d.CatalogLoading = false
			})
			return nil
		}
		updateData(func(d *modelsData) {
			d.LocalLoading = true
			d.CatalogLoading = true
		})
		fOver := cli.FollowLocalModels(p.Runtime.Ctx(), &llamacppv1.OverviewRequest{}, func(resp *llamacppv1.OverviewResponse) {
			updateData(func(d *modelsData) {
				d.Local = resp
				d.LocalLoading = false
			})
		}, icebath.FollowOptions{})
		fCat := cli.FollowModelCatalog(p.Runtime.Ctx(), &llamacppv1.CatalogRequest{}, func(resp *llamacppv1.CatalogResponse) {
			updateData(func(d *modelsData) {
				d.Catalog = resp.GetFits()
				d.CatalogLoading = false
			})
		}, icebath.FollowOptions{})
		return func() {
			fOver.Stop()
			fCat.Stop()
		}
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		setSelected(resolveTab(p.InitialSec))
		return nil
	}, state.On(p.InitialSec, p.NavSeq))

	svcs := p.Runtime.Services()

	applySetPrimary := func(provName, mdl, token, displayTitle string) {
		if svcs == nil || svcs.Providers == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Providers.SetPrimary(bg, &providerv1.SetPrimaryRequest{
				Provider: provName,
				Model:    mdl,
				Token:    token,
			})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			p.Runtime.RefreshProviders()
			if p.OnNotice != nil {
				msg := strings.TrimSpace(resp.GetSaid())
				if msg == "" {
					if mdl != "" {
						msg = "Active model: " + mdl
					} else {
						msg = "Primary provider set to " + displayTitle
					}
				}
				p.OnNotice(msg)
			}
			reloadProviders()
		}()
	}

	// Guard -> optional confirm modal -> SetPrimary (honors ProviderService.Guard/Allow contract).
	requestSetPrimary := func(provName, mdl, displayTitle string) {
		if svcs == nil || svcs.Providers == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			gResp, err := svcs.Providers.Guard(bg, &providerv1.GuardRequest{
				Provider: provName,
				Model:    mdl,
				Setting:  "model",
			})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if gResp != nil && gResp.GetNever() {
				if p.OnNotice != nil {
					msg := strings.TrimSpace(gResp.GetText())
					if msg == "" {
						msg = "This model is blocked by profile guards."
					}
					p.OnNotice(msg)
				}
				return
			}
			if gResp != nil && (len(gResp.GetWarnings()) > 0 || strings.TrimSpace(gResp.GetText()) != "") {
				setGuardDlg(&guardPending{
					Provider: provName,
					Model:    mdl,
					Title:    displayTitle,
					Resp:     gResp,
				})
				return
			}
			tok := ""
			if gResp != nil {
				tok = gResp.GetToken()
			}
			applySetPrimary(provName, mdl, tok, displayTitle)
		}()
	}

	// buildAuthSplit strictly follows server capability flags (signsIn, keyed, skipsCreds, needsAddr) + SignInService methods.
	// Never surfaces shell env-var workarounds or CLI token-paste hacks; keeps clean Title Case options (e.g. Add Claude Subscription, Add Local Claude Code, Add API Key).
	buildAuthSplit := func(
		btnID string,
		primary bool,
		subjectKind, subjectName, displayName string,
		signsIn bool,
		keyed bool,
		keyEnv []string,
		needsAddr bool,
		defaultURL string,
		skipsCreds bool,
	) element.Node {
		methods := data.SignInMethods[subjectKind+":"+subjectName]

		var oauthMethod *signinv1.Method
		var localMethods []*signinv1.Method
		for _, m := range methods {
			if m == nil || m.GetName() == "" {
				continue
			}
			lowName := strings.ToLower(m.GetName() + " " + m.GetTitle() + " " + m.GetType())
			if m.GetKind() == signinv1.MethodKind_METHOD_KIND_API_KEY || m.GetKind() == signinv1.MethodKind_METHOD_KIND_KEY_ENV {
				continue
			}
			// Omit CLI setup-token paste workarounds from the primary popover.
			if strings.Contains(lowName, "setup-token") || strings.Contains(lowName, "setup_token") || strings.Contains(lowName, "setup token") {
				continue
			}
			if oauthMethod == nil && (strings.Contains(lowName, "oauth") || (m.GetKind() == signinv1.MethodKind_METHOD_KIND_SIGN_IN && !strings.Contains(lowName, "claude-code") && !strings.Contains(lowName, "on the icebath computer"))) {
				oauthMethod = m
				continue
			}
			localMethods = append(localMethods, m)
		}

		formatAuthLabel := func(m *signinv1.Method, isLocal bool) string {
			raw := strings.TrimSpace(m.GetTitle())
			if raw == "" {
				raw = m.GetName()
			}
			low := strings.ToLower(raw)
			if isLocal || strings.Contains(low, "claude-code") || strings.Contains(low, "on the icebath computer") {
				if idx := strings.Index(low, " sign-in"); idx > 0 {
					raw = strings.TrimSpace(raw[:idx])
				}
				if strings.EqualFold(raw, "claude-code") || strings.EqualFold(raw, "claude code") {
					return "Add Local Claude Code"
				}
				return "Add Local " + raw
			}
			if strings.EqualFold(raw, "claude subscription") {
				return "Add Claude Subscription"
			}
			if strings.HasPrefix(low, "add ") || strings.HasPrefix(low, "sign in") {
				return raw
			}
			return "Add " + raw
		}

		runSignIn := func(methodName, title string) {
			if p.OnSignIn != nil {
				p.OnSignIn(engines.SignInRequest{
					Kind:   subjectKind,
					Name:   subjectName,
					Method: methodName,
					Title:  title,
				})
			}
		}

		makeConnect := func(mode string) func() {
			return func() {
				tgt := connectTarget{
					DisplayName:  displayName,
					Mode:         mode,
					NeedsAddress: needsAddr,
					DefaultURL:   defaultURL,
				}
				if subjectKind == icebath.SignInProvider {
					tgt.Provider = subjectName
				} else {
					tgt.Spec = subjectName
				}
				openConnect(tgt)
			}
		}

		hasOAuth := signsIn || oauthMethod != nil
		var defaultLabel string
		var onDefault func()
		var opts []kit.SplitOption

		switch {
		case (skipsCreds || (!keyed && !hasOAuth)) && subjectKind == icebath.SignInProviderKind:
			defaultLabel = "Add"
			if needsAddr {
				onDefault = makeConnect("address")
			} else {
				onDefault = func() {
					if svcs == nil || svcs.Providers == nil {
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						_, err := svcs.Providers.Add(bg, &providerv1.AddRequest{Spec: subjectName, BaseUrl: defaultURL})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						p.Runtime.RefreshProviders()
						if p.OnNotice != nil {
							p.OnNotice("Added provider " + displayName)
						}
						reloadProviders()
					}()
				}
			}
			if keyed {
				opts = append(opts, kit.SplitOption{ID: "api-key", Label: "Add API Key", Run: makeConnect("key")})
			}

		case hasOAuth:
			defaultLabel = "Sign in"
			dm := ""
			oauthLbl := "Sign in with Browser"
			if oauthMethod != nil {
				dm = oauthMethod.GetName()
				oauthLbl = formatAuthLabel(oauthMethod, false)
			}
			onDefault = func() { runSignIn(dm, "") }
			opts = append(opts, kit.SplitOption{ID: "oauth", Label: oauthLbl, Run: onDefault})
			for _, m := range localMethods {
				meth := m
				lbl := formatAuthLabel(meth, true)
				opts = append(opts, kit.SplitOption{
					ID:    "m-" + meth.GetName(),
					Label: lbl,
					Run:   func() { runSignIn(meth.GetName(), lbl) },
				})
			}
			if keyed {
				opts = append(opts, kit.SplitOption{ID: "api-key", Label: "Add API Key", Run: makeConnect("key")})
			}

		default:
			// API-key-only provider (e.g. DeepSeek, Groq, Arcee AI): single clean Add API Key CTA.
			defaultLabel = "Add API Key"
			onDefault = makeConnect("key")
			for _, m := range localMethods {
				meth := m
				lbl := formatAuthLabel(meth, true)
				opts = append(opts, kit.SplitOption{
					ID:    "m-" + meth.GetName(),
					Label: lbl,
					Run:   func() { runSignIn(meth.GetName(), lbl) },
				})
			}
		}

		tone := style.ToneAuto
		if primary {
			tone = style.Primary
		}
		if len(opts) == 0 || (len(opts) == 1 && opts[0].ID == "oauth") {
			if primary {
				return kit.PrimaryBtn(btnID, defaultLabel, tone, onDefault)
			}
			return kit.SecondaryBtn(btnID, defaultLabel, tone, onDefault)
		}
		return kit.SplitButton(kit.SplitButtonProps{
			ID:        btnID,
			Label:     defaultLabel,
			Primary:   primary,
			Tone:      tone,
			OnDefault: onDefault,
			Options:   opts,
		})
	}

	var extraLeft []element.Node
	if data.Providers != nil && data.Providers.GetPrimaryModel() != "" {
		extraLeft = append(extraLeft,
			component.Divider(component.Props{Width: style.Full, FG: t.Border}),
			component.Col(component.Props{Width: style.Full, Padding: style.XY(1, 0), Gap: 0, FlexShrink: style.Off},
				kit.StatusDot(t.Success, t.FGSecondary, data.Providers.GetPrimaryProvider()),
				component.Text(data.Providers.GetPrimaryModel(), style.Style{FG: t.FG, TextWrap: style.WrapTruncate}),
			),
		)
	}

	var rightNodes []element.Node
	if data.Err != "" {
		rightNodes = append(rightNodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	switch selected {
	case "llamacpp":
		rightNodes = append(rightNodes, renderLocalRuntime(t, p, data, setConfirmDlg)...)

	case "catalog":
		rightNodes = append(rightNodes, renderModelCatalog(t, p, data, localFilter, setLocalFilter)...)

	default:
		focusProv := ""
		if strings.HasPrefix(selected, "prov:") {
			focusProv = strings.TrimPrefix(selected, "prov:")
		}
		primaryProv := ""
		primaryModel := ""
		var provs []*providerv1.Provider
		if data.Providers != nil {
			primaryProv = data.Providers.GetPrimaryProvider()
			primaryModel = data.Providers.GetPrimaryModel()
			provs = data.Providers.GetProviders()
		}
		shownProvs := provs
		headTitle := "Providers"
		provSub := ""
		if focusProv != "" {
			shownProvs = nil
			for _, pr := range provs {
				if pr.GetName() == focusProv {
					shownProvs = []*providerv1.Provider{pr}
					if dn := strings.TrimSpace(pr.GetDisplayName()); dn != "" {
						headTitle = dn
					} else {
						headTitle = focusProv
					}
					break
				}
			}
			if len(shownProvs) == 0 {
				shownProvs = provs
			}
		} else if len(provs) > 0 {
			provSub = fmt.Sprintf("%d configured", len(provs))
		}

		// Unified Providers view: filter bar + Refresh inline (matching Skills/Services) when listing all providers;
		// Refresh in SectionHead only when focused on a single provider or when specs list is empty.
		showFilterBar := focusProv == "" && (len(data.Specs) > 0 || len(provs) > 0)
		var provHeadActs []element.Node
		if !showFilterBar {
			if data.ProvidersLoading && data.Providers != nil {
				provHeadActs = append(provHeadActs, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
			}
			provHeadActs = append(provHeadActs, kit.SecondaryBtn("prov-refresh", "Refresh", style.ToneAuto, reloadProviders))
		}
		rightNodes = append(rightNodes, kit.SectionHead(t, headTitle, provSub, provHeadActs...))

		if primaryModel != "" && focusProv == "" {
			rightNodes = append(rightNodes, kit.TintBar(t, style.Primary, 2,
				component.Text("Primary model: "+primaryProv+" / "+primaryModel, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			))
		}

		if (data.ProvidersLoading || data.SpecsLoading) && data.Providers == nil && len(data.Specs) == 0 {
			rightNodes = append(rightNodes, kit.LoadingRow(t, "Loading providers..."))
			break
		}

		q := ""
		if showFilterBar {
			totalCount := len(data.Specs)
			if totalCount == 0 {
				totalCount = len(provs)
			}
			placeholder := fmt.Sprintf("Filter %d providers...", totalCount)
			var filterRowItems []element.Node
			filterRowItems = append(filterRowItems, component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "models-spec-filter", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						Value: state.Bind(specFilter, setSpecFilter),
					},
					Placeholder: placeholder,
				},
				Prefix: "⌕ ",
			}))
			if data.ProvidersLoading || data.SpecsLoading {
				filterRowItems = append(filterRowItems, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
			}
			filterRowItems = append(filterRowItems, kit.SecondaryBtn("prov-refresh", "Refresh", style.ToneAuto, reloadProviders))
			rightNodes = append(rightNodes, component.Row(component.Props{
				Width:      style.Full,
				Gap:        1,
				AlignItems: style.Center,
				FlexShrink: style.Off,
			}, filterRowItems...))
			q = strings.ToLower(strings.TrimSpace(specFilter))
		}

		configuredSpecs := map[string]bool{}
		for _, pr := range provs {
			configuredSpecs[strings.ToLower(strings.TrimSpace(pr.GetName()))] = true
			if sp := strings.ToLower(strings.TrimSpace(pr.GetSpec())); sp != "" {
				configuredSpecs[sp] = true
			}
		}

		matchedConfigured := 0
		for _, pr := range shownProvs {
			prov := pr
			pname := prov.GetName()
			isPrimary := pname == primaryProv
			title := prov.GetDisplayName()
			if title == "" {
				title = pname
			}
			if q != "" && !strings.Contains(strings.ToLower(title+" "+pname+" "+prov.GetSpec()+" "+prov.GetBaseUrl()), q) {
				continue
			}
			matchedConfigured++

			var acts []element.Node
			if svcs != nil && svcs.Providers != nil {
				acts = append(acts, component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "prov-en-" + pname, Tooltip: "Enable or disable provider"},
						Value: state.Bind(!prov.GetDisabled(), func(enabled bool) {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								if _, err := svcs.Providers.SetEnabled(bg, &providerv1.SetEnabledRequest{Provider: pname, On: enabled}); err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								p.Runtime.RefreshProviders()
								reloadProviders()
							}()
						}),
					},
				}))
			}
			acts = append(acts, buildAuthSplit(
				"prov-signin-"+pname,
				false,
				icebath.SignInProvider,
				pname,
				title,
				prov.GetSignsIn(),
				prov.GetKeyed(),
				prov.GetKeyEnv(),
				false,
				prov.GetBaseUrl(),
				false,
			))
			if !isPrimary && prov.GetReady() && !prov.GetDisabled() && svcs != nil && svcs.Providers != nil {
				defMdl := prov.GetDefaultModel()
				if defMdl == "" {
					if mr := data.ProviderModels[pname]; mr != nil && len(mr.GetModels()) > 0 {
						defMdl = mr.GetModels()[0]
					}
				}
				acts = append(acts, kit.PrimaryBtn("prov-primary-"+pname, "Set primary", style.Primary, func() {
					requestSetPrimary(pname, defMdl, title)
				}))
			}
			if svcs != nil && svcs.Providers != nil {
				acts = append(acts, kit.SecondaryBtn("prov-rm-"+pname, "Remove", style.ToneAuto, func() {
					setConfirmDlg(&confirmModelAction{
						ID:      "prov-rm-confirm-" + pname,
						Title:   "Remove " + title + "?",
						Message: "This removes the provider, its saved accounts, and references in settings.",
						Label:   "Remove",
						Run: func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								resp, err := svcs.Providers.Remove(bg, &providerv1.RemoveRequest{Provider: pname})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								p.Runtime.RefreshProviders()
								if p.OnNotice != nil {
									msg := strings.TrimSpace(resp.GetSaid())
									if msg == "" {
										msg = "Removed " + title
									}
									p.OnNotice(msg)
								}
								reloadProviders()
							}()
						},
					})
				}))
			}

			var cardRows []element.Node
			if !prov.GetReady() && !prov.GetDisabled() && strings.TrimSpace(prov.GetWhy()) != "" {
				cardRows = append(cardRows, component.Text(prov.GetWhy(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
			}

			// Real advertised models from ProviderService.Models(Cached: true), falling back to prov.GetModels()
			var allModels []string
			var unlisted string
			if mr := data.ProviderModels[pname]; mr != nil {
				allModels = mr.GetModels()
				unlisted = strings.TrimSpace(mr.GetUnlisted())
			}
			if len(allModels) == 0 {
				allModels = prov.GetModels()
			}
			if len(allModels) == 0 && prov.GetDefaultModel() != "" {
				allModels = []string{prov.GetDefaultModel()}
			}

			if !prov.GetDisabled() {
				if len(allModels) > 0 {
					showAll := expandedProvs[pname]
					shown := allModels
					if !showAll && len(shown) > 8 {
						shown = shown[:8]
					}
					var modelBtns []element.Node
					for _, m := range shown {
						mdl := m
						tone := style.ToneAuto
						if isPrimary && mdl == primaryModel {
							tone = style.Primary
						}
						modelBtns = append(modelBtns, kit.SecondaryBtn("mdl-"+pname+"-"+mdl, mdl, tone, func() {
							requestSetPrimary(pname, mdl, title)
						}))
					}
					if len(allModels) > 8 {
						toggleLabel := fmt.Sprintf("+%d more", len(allModels)-8)
						if showAll {
							toggleLabel = "Show fewer"
						}
						modelBtns = append(modelBtns, kit.PlainBtn("mdl-more-"+pname, toggleLabel, t.Primary, false, func() {
							next := make(map[string]bool, len(expandedProvs)+1)
							for k, v := range expandedProvs {
								next[k] = v
							}
							next[pname] = !showAll
							setExpandedProvs(next)
						}))
					}
					cardRows = append(cardRows, component.Row(component.Props{Gap: 1, FlexWrap: style.On}, modelBtns...))
				} else if unlisted != "" {
					cardRows = append(cardRows, component.Text(unlisted, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				} else {
					cardRows = append(cardRows, component.Text("Connect credentials to list models", style.Style{FG: t.FGSecondary}))
				}
			}

			// Render connected accounts with active badge, Use, and Remove actions.
			if accounts := prov.GetAccounts(); len(accounts) > 0 {
				for _, acc := range accounts {
					ac := acc
					accTitle := ac.GetTitle()
					if accTitle == "" {
						accTitle = ac.GetIdentity()
					}
					if accTitle == "" {
						accTitle = ac.GetName()
					}
					accDot := t.FGSecondary
					switch ac.GetStatus() {
					case "ready":
						accDot = t.Success
					case "limited", "needs_sign_in":
						accDot = t.Warning
					case "dead", "unavailable":
						accDot = t.Danger
					}
					var accActs []element.Node
					if len(accounts) > 1 && !ac.GetActive() && svcs != nil && svcs.Providers != nil {
						accName := ac.GetName()
						accActs = append(accActs, kit.SecondaryBtn("acc-use-"+pname+"-"+accName, "Use", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								if _, err := svcs.Providers.UseAccount(bg, &providerv1.UseAccountRequest{Provider: pname, Account: accName}); err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								reloadProviders()
							}()
						}))
					}
					if ac.GetFromProfile() == "" && svcs != nil && svcs.Providers != nil {
						accName := ac.GetName()
						accActs = append(accActs, kit.SecondaryBtn("acc-rm-"+pname+"-"+accName, "Remove", style.ToneAuto, func() {
							setConfirmDlg(&confirmModelAction{
								ID:      "acc-rm-confirm-" + pname + "-" + accName,
								Title:   "Remove account " + accTitle + "?",
								Message: "Removes saved credentials for " + accTitle + " on " + title + ".",
								Label:   "Remove",
								Run: func() {
									go func() {
										bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
										defer cancel()
										if _, err := svcs.Providers.RemoveAccount(bg, &providerv1.RemoveAccountRequest{Provider: pname, Account: accName}); err != nil {
											if p.OnNotice != nil {
												p.OnNotice(rt.DescribeError(err).Message)
											}
											return
										}
										p.Runtime.RefreshProviders()
										reloadProviders()
									}()
								},
							})
						}))
					}
					accMeta := ac.GetIdentity()
					accDesc := ac.GetStanding()
					if ac.GetTrouble() != "" {
						accDesc = ac.GetTrouble()
					}
					cardRows = append(cardRows, kit.DotListRow(t, accDot, accTitle, accMeta, accDesc, accActs...))
				}
			}

			// Surface Sign-in proxy dynamically ONLY on provider(s) that register an upstream.
			if px := data.ProxyStatus; px != nil {
				for _, offer := range px.GetOffers() {
					up := offer.GetUpstream()
					if up == nil {
						continue
					}
					upProv := strings.ToLower(strings.TrimSpace(up.GetProvider()))
					if upProv == "" || (!strings.EqualFold(upProv, prov.GetSpec()) && !strings.EqualFold(upProv, pname)) {
						continue
					}
					pxDesc := up.GetAbout()
					if px.GetListening() && px.GetBaseUrl() != "" {
						pxDesc = "Listening at " + px.GetBaseUrl()
					} else if px.GetProblem() != "" {
						pxDesc = px.GetProblem()
					} else if !offer.GetReady() && offer.GetRemedy() != "" {
						pxDesc = offer.GetRemedy()
					}
					upName := up.GetName()
					pxMeta := "Off"
					if px.GetEnabled() && px.GetListening() {
						pxMeta = "Listening"
					} else if px.GetEnabled() {
						pxMeta = "Enabled"
					}
					pxToggle := component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "prov-proxy-" + pname},
							Value: state.Bind(px.GetEnabled(), func(next bool) {
								cli := p.Runtime.Client()
								if cli == nil {
									return
								}
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
									defer cancel()
									var vals []icebath.SettingValue
									if next && upName != "" {
										vals = append(vals, icebath.SettingValue{Key: "signin_proxy.upstream", Value: upName})
									}
									vals = append(vals, icebath.SettingValue{Key: "signin_proxy.enabled", Value: next})
									res, err := cli.SaveSettings(bg, icebath.SettingsSave{
										Values:    vals,
										Consented: true,
									})
									if err != nil {
										if p.OnNotice != nil {
											p.OnNotice(rt.DescribeError(err).Message)
										}
										return
									}
									if p.OnNotice != nil {
										if res != nil && res.Note != "" {
											p.OnNotice(res.Note)
										} else if next {
											p.OnNotice("Sign-in proxy enabled")
										} else {
											p.OnNotice("Sign-in proxy disabled")
										}
									}
									reloadProviders()
								}()
							}),
						},
					})
					cardRows = append(cardRows, kit.SettingRow(t, "Sign-in proxy", pxMeta, pxDesc, pxToggle, false))
				}
			}

			headerRight := component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, acts...)
			if card := kit.GroupCard(t, title, prov.GetBaseUrl(), headerRight, cardRows...); card != nil {
				rightNodes = append(rightNodes, card)
			}
		}

		// Render available (unconfigured) providers directly below configured providers — ZERO redundant "Add provider" tab!
		if focusProv == "" {
			type specBucket struct {
				title string
				rows  []element.Node
			}
			var buckets []*specBucket
			bucketByTitle := map[string]*specBucket{}
			for _, sp := range data.Specs {
				spec := sp
				if configuredSpecs[strings.ToLower(strings.TrimSpace(spec.GetName()))] {
					continue
				}
				title := spec.GetDisplayName()
				if title == "" {
					title = spec.GetName()
				}
				if q != "" && !strings.Contains(strings.ToLower(title+" "+spec.GetName()+" "+spec.GetDescription()+" "+strings.Join(spec.GetAliases(), " ")), q) {
					continue
				}
				isACP := strings.EqualFold(spec.GetApiMode(), "acp")
				skips := spec.GetSkipsCredentials() || isACP
				keyed := spec.GetKeyed() && !isACP
				act := buildAuthSplit(
					"spec-signin-"+spec.GetName(),
					true,
					icebath.SignInProviderKind,
					spec.GetName(),
					title,
					spec.GetSignsIn(),
					keyed,
					spec.GetKeyEnv(),
					spec.GetNeedsAddress(),
					"",
					skips,
				)
				specMeta := ""
				if src := strings.TrimSpace(spec.GetDetectedSource()); src != "" {
					specMeta = "Detected: " + src
				}
				row := kit.ListRow(t, title, specMeta, spec.GetDescription(), act)

				gt := strings.TrimSpace(spec.GetGroupTitle())
				if gt == "" {
					gt = "Online"
				}
				b, ok := bucketByTitle[gt]
				if !ok {
					b = &specBucket{title: gt}
					bucketByTitle[gt] = b
					buckets = append(buckets, b)
				}
				b.rows = append(b.rows, row)
			}
			if len(buckets) > 0 {
				for _, b := range buckets {
					cardTitle := b.title
					if strings.EqualFold(cardTitle, "Online") {
						if len(shownProvs) > 0 {
							cardTitle = "Available providers"
						} else {
							cardTitle = ""
						}
					}
					if card := kit.GroupCard(t, cardTitle, "", nil, b.rows...); card != nil {
						rightNodes = append(rightNodes, card)
					}
				}
			} else if matchedConfigured == 0 && q != "" {
				rightNodes = append(rightNodes, kit.EmptyState(t, "No providers match \""+specFilter+"\"", "Clear the filter to see all available providers", nil))
			} else if len(shownProvs) == 0 && len(data.Specs) == 0 {
				rightNodes = append(rightNodes, kit.EmptyState(t, "No providers reported", "Refresh to query available providers", kit.SecondaryBtn("specs-refresh-empty", "Refresh", style.ToneAuto, reloadProviders)))
			}
		}
	}

	// Uniform 2-level Tree rail matching Settings:
	//   ⌄ Remote  -> Providers, <connected providers...>
	//   ⌄ Local   -> Runtime, Catalog
	// Folder headers expand/collapse ONLY (never act as page links); zero "+" hack, zero redundant "Add provider" tab.
	var cfgProvs []*providerv1.Provider
	if data.Providers != nil {
		cfgProvs = data.Providers.GetProviders()
	}

	remoteChildren := make([]modelsTreeNode, 0, len(cfgProvs)+1)
	remoteChildren = append(remoteChildren, modelsTreeNode{Key: "providers", Label: "Providers"})
	for _, pr := range cfgProvs {
		pname := pr.GetName()
		lbl := strings.TrimSpace(pr.GetDisplayName())
		if lbl == "" {
			lbl = pname
		}
		remoteChildren = append(remoteChildren, modelsTreeNode{Key: "prov:" + pname, Label: lbl})
	}

	treeRoots := []modelsTreeNode{
		{
			Key:      "grp:remote",
			Label:    "Remote",
			IsFolder: true,
			Children: remoteChildren,
		},
		{
			Key:      "grp:local",
			Label:    "Local",
			IsFolder: true,
			Children: []modelsTreeNode{
				{Key: "llamacpp", Label: "Runtime"},
				{Key: "catalog", Label: "Catalog"},
			},
		},
	}

	var workbench *element.Element
	if p.Viewport.W < kit.WideFrom {
		choices := []component.Choice[string]{
			{Item: component.Item{Label: "Remote · Providers"}, Value: "providers"},
		}
		for _, pr := range cfgProvs {
			lbl := strings.TrimSpace(pr.GetDisplayName())
			if lbl == "" {
				lbl = pr.GetName()
			}
			choices = append(choices, component.Choice[string]{
				Item:  component.Item{Label: "Remote · " + lbl},
				Value: "prov:" + pr.GetName(),
			})
		}
		choices = append(choices,
			component.Choice[string]{Item: component.Item{Label: "Local · Runtime"}, Value: "llamacpp"},
			component.Choice[string]{Item: component.Item{Label: "Local · Catalog"}, Value: "catalog"},
		)
		workbench = component.Col(component.Props{
			Width:     style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
			Padding:   style.Edges{Top: 1},
			Gap:       1,
		},
			component.Box(component.Props{Width: style.Full, Padding: style.Edges{Right: 1}, FlexShrink: style.Off},
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "models-split-compact-sec", Width: style.Full},
						Value: state.Bind(selected, setSelected),
					},
					Choices: component.Choices[string]{Options: choices},
				}),
			),
			kit.ScrollBody(false, rightNodes...),
		)
	} else {
		longest := text.Width("Providers")
		for _, pr := range cfgProvs {
			lbl := strings.TrimSpace(pr.GetDisplayName())
			if lbl == "" {
				lbl = pr.GetName()
			}
			if w := text.Width(lbl); w > longest {
				longest = w
			}
		}
		// Tree folder indent + leaf text + breathing room + split gutter.
		leftCols := longest + 12
		if leftCols < 22 {
			leftCols = 22
		}
		if leftCols > 28 {
			leftCols = 28
		}

		leftChildren := []element.Node{
			component.Text("Models", style.Style{
				FG:         t.FGHighlight,
				Attrs:      style.Bold,
				Padding:    style.Edges{Left: 1, Bottom: 1},
				FlexShrink: style.Off,
			}),
			component.Tree(component.TreeProps[modelsTreeNode]{
				Collection: component.Collection[modelsTreeNode]{
					Props:    component.Props{ID: "models-tree", Label: "Models navigation", Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero},
					Items:    treeRoots,
					ItemKey:  func(it modelsTreeNode) string { return it.Key },
					ItemText: func(it modelsTreeNode) string { return it.Label },
					Selected: state.Bind(selected, nil),
					OnSelect: func(e component.Entry[modelsTreeNode]) {
						if !e.Item.IsFolder {
							setSelected(e.Key)
						}
					},
					ScrollMargin: 1,
				},
				Children: func(it modelsTreeNode) []modelsTreeNode { return it.Children },
				Leaf:     func(it modelsTreeNode) bool { return !it.IsFolder },
				Expanded: state.Bind(expanded, setExpanded),
				Render: func(e component.Entry[modelsTreeNode]) element.Node {
					look := style.Style{TextWrap: style.WrapTruncate, FG: t.FGSecondary}
					switch {
					case e.Item.IsFolder:
						look.Ink = style.Ink{FG: t.FG, Attrs: style.Bold}
					case e.Key == selected:
						look.Ink = style.Ink{FG: t.Primary, Attrs: style.Bold}
					}
					return component.Text(e.Item.Label, look)
				},
			}),
		}
		if len(extraLeft) > 0 {
			leftChildren = append(leftChildren, component.Col(component.Props{
				Width:      style.Full,
				Padding:    style.Edges{Right: 1, Bottom: 1},
				Gap:        1,
				FlexShrink: style.Off,
			}, extraLeft...))
		}
		leftPane := component.Col(component.Props{
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
			Padding:   style.Edges{Top: 1},
		}, leftChildren...)
		workbench = kit.WorkbenchCols("models-split", p.Viewport, leftCols, leftPane, kit.ScrollBody(false, rightNodes...))
	}

	var overlays []element.Node

	// 1. Direct credential / address Dialog (unified Elevation-1 ModalDialog with Elevation: Flat inputs)
	if connectDlg != nil {
		tgt := *connectDlg
		dlgTitle := "Add API key · " + tgt.DisplayName
		fieldLabel := "API key"
		placeholder := "sk-..."
		fieldKey := "api_key"
		var mask rune = '•'
		isAddrOnly := tgt.Mode == "address"
		switch tgt.Mode {
		case "token":
			dlgTitle = "Add token · " + tgt.DisplayName
			fieldLabel = "Access or setup token"
			placeholder = "Paste token..."
		case "env":
			dlgTitle = "Use environment variable · " + tgt.DisplayName
			fieldLabel = "Environment variable name"
			placeholder = "API_KEY_ENV"
			fieldKey = "key_env"
			mask = 0
		case "address":
			dlgTitle = "Add " + tgt.DisplayName
		}

		submitConnect := func() {
			if svcs == nil || svcs.Providers == nil || credBusy {
				return
			}
			if isAddrOnly {
				addr := strings.TrimSpace(credURL)
				if addr == "" {
					setCredErr("Base URL is required for " + tgt.DisplayName + ".")
					return
				}
				setCredBusy(true)
				setCredErr("")
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					_, err := svcs.Providers.Add(bg, &providerv1.AddRequest{
						Spec:    tgt.Spec,
						Title:   strings.TrimSpace(credTitle),
						BaseUrl: addr,
					})
					setCredBusy(false)
					if err != nil {
						setCredErr(rt.DescribeError(err).Message)
						return
					}
					setConnectDlg(nil)
					p.Runtime.RefreshProviders()
					if p.OnNotice != nil {
						p.OnNotice("Added " + tgt.DisplayName)
					}
					reloadProviders()
				}()
				return
			}

			val := strings.TrimSpace(credSecret)
			if val == "" {
				setCredErr(fieldLabel + " is required.")
				return
			}
			if tgt.NeedsAddress && strings.TrimSpace(credURL) == "" {
				setCredErr("Base URL is required for " + tgt.DisplayName + ".")
				return
			}
			setCredBusy(true)
			setCredErr("")
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				_, err := svcs.Providers.Connect(bg, &providerv1.ConnectRequest{
					Provider: tgt.Provider,
					Spec:     tgt.Spec,
					Title:    strings.TrimSpace(credTitle),
					BaseUrl:  strings.TrimSpace(credURL),
					Fields:   map[string]string{fieldKey: val},
				})
				setCredBusy(false)
				if err != nil {
					setCredErr(rt.DescribeError(err).Message)
					return
				}
				setConnectDlg(nil)
				p.Runtime.RefreshProviders()
				if p.OnNotice != nil {
					p.OnNotice("Connected " + tgt.DisplayName)
				}
				reloadProviders()
			}()
		}

		var dlgBody []element.Node
		if !isAddrOnly {
			dlgBody = append(dlgBody, component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text(fieldLabel, style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{
								ID:        "connect-secret-input",
								Width:     style.Full,
								Material:  style.Panel,
								Elevation: style.Flat,
								AutoFocus: true,
								Disabled:  credBusy,
							},
							Value: state.Bind(credSecret, setCredSecret),
						},
						Placeholder: placeholder,
						OnSubmit:    func(string) { submitConnect() },
					},
					Mask: mask,
				}),
			))
		}
		if tgt.NeedsAddress || isAddrOnly {
			dlgBody = append(dlgBody, component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Base URL", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{
								ID:        "connect-url-input",
								Width:     style.Full,
								Material:  style.Panel,
								Elevation: style.Flat,
								AutoFocus: isAddrOnly,
								Disabled:  credBusy,
							},
							Value: state.Bind(credURL, setCredURL),
						},
						Placeholder: "https://api.example.com/v1",
						OnSubmit:    func(string) { submitConnect() },
					},
				}),
			))
		}
		dlgBody = append(dlgBody, component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text("Account label (optional)", style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        "connect-title-input",
							Width:     style.Full,
							Material:  style.Panel,
							Elevation: style.Flat,
							Disabled:  credBusy,
						},
						Value: state.Bind(credTitle, setCredTitle),
					},
					Placeholder: "Work or Personal",
					OnSubmit:    func(string) { submitConnect() },
				},
			}),
		))
		if credBusy {
			dlgBody = append(dlgBody, kit.LoadingRow(t, "Verifying credentials..."))
		}
		if credErr != "" {
			dlgBody = append(dlgBody, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(credErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}

		saveLbl := "Connect"
		if isAddrOnly {
			saveLbl = "Add"
		}
		var dlgActions []element.Node
		dlgActions = append(dlgActions, kit.SecondaryBtn("connect-cancel", "Cancel", style.ToneAuto, func() {
			if !credBusy {
				setConnectDlg(nil)
			}
		}))
		if !credBusy {
			dlgActions = append(dlgActions, kit.PrimaryBtn("connect-save", saveLbl, style.Primary, submitConnect))
		}

		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "models-connect-dialog",
			Title:    dlgTitle,
			MaxWidth: 62,
			OnClose: func() {
				if !credBusy {
					setConnectDlg(nil)
				}
			},
			Actions: dlgActions,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, dlgBody...)))
	}

	// 2. Model Guard Confirmation Dialog (ProviderService.Guard + Allow + SetPrimary)
	if guardDlg != nil {
		gp := guardDlg
		gResp := gp.Resp
		title := strings.TrimSpace(gResp.GetTitle())
		if title == "" {
			title = "Confirm model selection"
		}
		var body []element.Node
		if txt := strings.TrimSpace(gResp.GetText()); txt != "" {
			body = append(body, component.Text(txt, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
		}
		for _, w := range gResp.GetWarnings() {
			if w == nil || w.GetText() == "" {
				continue
			}
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, strings.TrimSpace(w.GetTitle()+": "+w.GetText())))
		}
		hasOnce := false
		hasAlways := gResp.GetLasting()
		for _, ans := range gResp.GetAnswers() {
			switch ans {
			case providerv1.GuardAnswer_GUARD_ANSWER_ONCE:
				hasOnce = true
			case providerv1.GuardAnswer_GUARD_ANSWER_ALWAYS:
				hasAlways = true
			}
		}
		if !hasOnce && !hasAlways {
			hasAlways = true
		}

		var acts []element.Node
		acts = append(acts, kit.SecondaryBtn("guard-cancel", "Cancel", style.ToneAuto, func() { setGuardDlg(nil) }))
		if hasOnce {
			acts = append(acts, kit.SecondaryBtn("guard-once", "Use once", style.ToneAuto, func() {
				setGuardDlg(nil)
				applySetPrimary(gp.Provider, gp.Model, gResp.GetToken(), gp.Title)
			}))
		}
		if hasAlways {
			acts = append(acts, kit.PrimaryBtn("guard-always", "Allow and use", style.Primary, func() {
				setGuardDlg(nil)
				go func() {
					if svcs != nil && svcs.Providers != nil {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						_, _ = svcs.Providers.Allow(bg, &providerv1.AllowRequest{Provider: gp.Provider, Model: gp.Model})
						cancel()
					}
					applySetPrimary(gp.Provider, gp.Model, gResp.GetToken(), gp.Title)
				}()
			}))
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "models-guard-dialog",
			Title:    title,
			MaxWidth: 62,
			OnClose:  func() { setGuardDlg(nil) },
			Actions:  acts,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...)))
	}

	// 3. Destructive confirmation dialog (provider/account/local-model deletion)
	if confirmDlg != nil {
		cd := confirmDlg
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           cd.ID,
			Title:        cd.Title,
			Message:      cd.Message,
			ConfirmLabel: cd.Label,
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmDlg(nil) },
			OnConfirm: func() {
				setConfirmDlg(nil)
				if cd.Run != nil {
					cd.Run()
				}
			},
		}))
	}

	if len(overlays) == 0 {
		return workbench
	}
	return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero}, append([]element.Node{workbench}, overlays...)...)
})

func renderLocalRuntime(
	t style.Theme,
	p ModelsViewProps,
	data modelsData,
	setConfirmDlg func(*confirmModelAction),
) []element.Node {
	svcs := p.Runtime.Services()
	nodes := []element.Node{
		kit.SectionHead(t, "Local Runtime", "Hardware-aware GGUF runtime"),
	}

	// 1. Hardware & Engine status
	if data.Local != nil {
		hwLabelRow := func(title, meta string) element.Node {
			return component.Row(component.Props{
				Width:          style.Full,
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Center,
				Gap:            2,
				FlexShrink:     style.Off,
			},
				component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Text(meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate, FlexShrink: style.On}),
			)
		}
		var hwRows []element.Node
		for _, g := range data.Local.GetGpus() {
			if g.GetShared() {
				meta := strings.TrimSpace(g.GetVendor() + " · shared memory")
				if g.GetDriver() != "" {
					meta += " · " + g.GetDriver()
				}
				if g.GetMemory() > 0 {
					used := g.GetMemory() - g.GetFree()
					if used < 0 {
						used = 0
					}
					ratio := float64(used) / float64(g.GetMemory())
					hwRows = append(hwRows, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
						hwLabelRow(g.GetName(), fmt.Sprintf("%s · %s / %s shared", g.GetVendor(), kit.FormatBytes(used), kit.FormatBytes(g.GetMemory()))),
						component.Progress(component.ProgressProps{Props: component.Props{Width: style.Full}, Value: ratio, ShowPercent: true}),
					))
				} else {
					hwRows = append(hwRows, kit.ListRow(t, g.GetName(), meta, "", nil))
				}
				continue
			}
			used := g.GetMemory() - g.GetFree()
			if used < 0 {
				used = 0
			}
			ratio := 0.0
			if g.GetMemory() > 0 {
				ratio = float64(used) / float64(g.GetMemory())
			}
			hwRows = append(hwRows, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				hwLabelRow(g.GetName(), fmt.Sprintf("%s · %.1f / %.1f GiB VRAM", g.GetVendor(), float64(used)/(1<<30), float64(g.GetMemory())/(1<<30))),
				component.Progress(component.ProgressProps{Props: component.Props{Width: style.Full}, Value: ratio, ShowPercent: true}),
			))
		}
		if data.Local.GetMemoryTotal() > 0 {
			usedRam := data.Local.GetMemoryTotal() - data.Local.GetMemoryAvailable()
			if usedRam < 0 {
				usedRam = 0
			}
			ratio := float64(usedRam) / float64(data.Local.GetMemoryTotal())
			hwRows = append(hwRows, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				hwLabelRow("System memory", fmt.Sprintf("%.1f / %.1f GiB", float64(usedRam)/(1<<30), float64(data.Local.GetMemoryTotal())/(1<<30))),
				component.Progress(component.ProgressProps{Props: component.Props{Width: style.Full}, Value: ratio, ShowPercent: true}),
			))
		}
		// Engine runtime + disk space row
		engineDot := t.Warning
		var engineActs []element.Node
		if strings.TrimSpace(data.Local.GetEngine()) != "" {
			engineDot = t.Success
		} else if svcs != nil && svcs.LocalModels != nil {
			engineActs = append(engineActs, kit.PrimaryBtn("local-install-engine", "Install engine", style.Primary, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.LocalModels.Install(bg, &llamacppv1.InstallRequest{})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						msg := "Installing llama.cpp engine"
						if j := resp.GetJob(); j != nil && j.GetTitle() != "" {
							msg = "Started: " + j.GetTitle()
						}
						p.OnNotice(msg)
					}
				}()
			}))
		}
		var diskMeta []string
		if eng := strings.TrimSpace(data.Local.GetEngine()); eng != "" {
			if ver := strings.TrimSpace(data.Local.GetEngineVersion()); ver != "" {
				diskMeta = append(diskMeta, ver)
			}
		}
		if data.Local.GetFree() > 0 {
			diskMeta = append(diskMeta, kit.FormatBytes(data.Local.GetFree())+" free")
		}
		if srv := data.Local.GetServer(); srv != nil && srv.GetRunning() {
			diskMeta = append(diskMeta, fmt.Sprintf("port %d", srv.GetPort()))
		}
		hwRows = append(hwRows, kit.DotListRow(t, engineDot, "llama.cpp runtime", strings.Join(diskMeta, " · "), data.Local.GetUnready(), engineActs...))

		if card := kit.GroupCard(t, "Hardware and runtime", "", nil, hwRows...); card != nil {
			nodes = append(nodes, card)
		}
	} else if data.LocalLoading {
		nodes = append(nodes, kit.LoadingRow(t, "Inspecting hardware and local runtime..."))
	}

	// 2. Active download / engine install jobs (ALWAYS visible before catalog early return!)
	if jobs := engines.JobsPanel(engines.JobsPanelProps{
		Runtime:       p.Runtime,
		FilterOwner:   "local-models",
		HideWhenEmpty: true,
		Title:         "Downloads and setup",
		OnNotice:      p.OnNotice,
	}); jobs != nil {
		nodes = append(nodes, jobs)
	}

	// 3. Downloaded local models
	if data.Local != nil && len(data.Local.GetModels()) > 0 {
		primaryLocal := data.Local.GetPrimary()
		var dlRows []element.Node
		for _, m := range data.Local.GetModels() {
			mdl := m
			title := mdl.GetName()
			if title == "" {
				title = mdl.GetId()
			}
			var metaParts []string
			if mdl.GetQuant() != "" {
				metaParts = append(metaParts, mdl.GetQuant())
			}
			if mdl.GetSize() > 0 {
				metaParts = append(metaParts, kit.FormatBytes(mdl.GetSize()))
			}
			var caps []string
			if mdl.GetTools() {
				caps = append(caps, "tools")
			}
			if mdl.GetThinks() {
				caps = append(caps, "reasoning")
			}
			if mdl.GetSees() {
				caps = append(caps, "vision")
			}
			if len(caps) > 0 {
				metaParts = append(metaParts, strings.Join(caps, ", "))
			}

			var acts []element.Node
			isPrim := primaryLocal != "" && primaryLocal == mdl.GetId()
			dlDot := style.NoColor
			if isPrim {
				dlDot = t.Success
			} else if svcs != nil && svcs.LocalModels != nil {
				mid := mdl.GetId()
				acts = append(acts, kit.PrimaryBtn("local-use-"+mid, "Use", style.Primary, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
						defer cancel()
						resp, err := svcs.LocalModels.Use(bg, &llamacppv1.ModelRequest{Model: mid})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						p.Runtime.RefreshProviders()
						if p.OnNotice != nil {
							msg := "Switching to " + title
							if j := resp.GetJob(); j != nil && j.GetTitle() != "" {
								msg = "Started: " + j.GetTitle()
							}
							p.OnNotice(msg)
						}
					}()
				}))
			}
			if svcs != nil && svcs.LocalModels != nil {
				mid := mdl.GetId()
				acts = append(acts, kit.SecondaryBtn("local-del-"+mid, "Delete", style.ToneAuto, func() {
					setConfirmDlg(&confirmModelAction{
						ID:      "local-del-confirm-" + mid,
						Title:   "Delete " + title + "?",
						Message: fmt.Sprintf("Unloads the model and deletes %s from disk.", kit.FormatBytes(mdl.GetSize())),
						Label:   "Delete",
						Run: func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
								defer cancel()
								resp, err := svcs.LocalModels.Delete(bg, &llamacppv1.ModelRequest{Model: mid})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									msg := strings.TrimSpace(resp.GetSaid())
									if msg == "" {
										msg = "Deleted " + title
									}
									p.OnNotice(msg)
								}
							}()
						},
					})
				}))
			}
			dlRows = append(dlRows, kit.DotListRow(t, dlDot, title, strings.Join(metaParts, " · "), mdl.GetProblem(), acts...))
		}
		if card := kit.GroupCard(t, "Downloaded models", fmt.Sprintf("%d on disk", len(dlRows)), nil, dlRows...); card != nil {
			nodes = append(nodes, card)
		}
	}

	return nodes
}

func renderModelCatalog(
	t style.Theme,
	p ModelsViewProps,
	data modelsData,
	localFilter string,
	setLocalFilter func(string),
) []element.Node {
	svcs := p.Runtime.Services()

	refreshCatalog := func() {
		if svcs == nil || svcs.LocalModels == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			resp, err := svcs.LocalModels.Refresh(bg, &llamacppv1.RefreshRequest{})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if p.OnNotice != nil {
				msg := strings.TrimSpace(resp.GetSaid())
				if msg == "" {
					msg = "Refreshed local model catalog"
				}
				p.OnNotice(msg)
			}
		}()
	}

	var catHeadActs []element.Node
	if data.CatalogLoading && len(data.Catalog) > 0 {
		catHeadActs = append(catHeadActs, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
	}
	catHeadActs = append(catHeadActs, kit.SecondaryBtn("local-refresh", "Refresh catalog", style.ToneAuto, refreshCatalog))
	nodes := []element.Node{
		kit.SectionHead(t, "Model Catalog", "Hardware-fit local models", catHeadActs...),
	}

	if len(data.Catalog) == 0 {
		if data.CatalogLoading {
			nodes = append(nodes, kit.LoadingRow(t, "Fetching hardware-fit model catalog..."))
			return nodes
		}
		nodes = append(nodes, kit.EmptyState(t, "No catalog entries loaded", "Refresh the catalog to browse GGUF models that fit this computer",
			kit.PrimaryBtn("local-scan", "Refresh catalog", style.Primary, refreshCatalog),
		))
		return nodes
	}

	if len(data.Catalog) > 8 {
		nodes = append(nodes, component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "local-catalog-filter", Width: style.Full},
					Value: state.Bind(localFilter, setLocalFilter),
				},
				Placeholder: "Filter local models...",
			},
			Prefix: "⌕ ",
		}))
	}

	q := strings.ToLower(strings.TrimSpace(localFilter))
	var catRows []element.Node
	for _, fit := range data.Catalog {
		f := fit
		if q != "" && !strings.Contains(strings.ToLower(f.GetName()+" "+f.GetRepo()+" "+f.GetQuant()+" "+f.GetDescription()+" "+f.GetWhy()), q) {
			continue
		}
		dot := t.Success
		fitLabel := fmt.Sprintf("%s · %.1f GiB", f.GetQuant(), float64(f.GetSize())/(1<<30))
		if !f.GetFits() {
			dot = t.Danger
		} else if f.GetSpilled() {
			dot = t.Warning
			fitLabel += " · spills to RAM"
		}
		if f.GetSpeed() > 0 {
			fitLabel += fmt.Sprintf(" · %.0f tok/s", f.GetSpeed())
		}

		var right []element.Node
		if svcs != nil && svcs.LocalModels != nil {
			if f.GetDownloaded() != "" {
				dlID := f.GetDownloaded()
				right = append(right, kit.PrimaryBtn("local-cat-use-"+f.GetId(), "Use", style.Primary, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
						defer cancel()
						resp, err := svcs.LocalModels.Use(bg, &llamacppv1.ModelRequest{Model: dlID})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						p.Runtime.RefreshProviders()
						if p.OnNotice != nil {
							msg := "Using " + f.GetName()
							if j := resp.GetJob(); j != nil && j.GetTitle() != "" {
								msg = "Started: " + j.GetTitle()
							}
							p.OnNotice(msg)
						}
					}()
				}))
			} else {
				entryID := f.GetId()
				fname := f.GetName()
				right = append(right, kit.PrimaryBtn("local-dl-"+entryID, "Download", style.Primary, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
						defer cancel()
						_, err := svcs.LocalModels.Download(bg, &llamacppv1.DownloadRequest{Entry: entryID})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						if p.OnNotice != nil {
							p.OnNotice("Started download: " + fname)
						}
					}()
				}))
			}
		}

		meta := fitLabel
		if f.GetRecommended() {
			meta = "recommended · " + meta
		}
		desc := strings.TrimSpace(f.GetDescription())
		if desc == "" {
			desc = strings.TrimSpace(f.GetWhy())
		}
		catRows = append(catRows, kit.DotListRow(t, dot, f.GetName(), meta, desc, right...))
	}
	if len(catRows) == 0 {
		nodes = append(nodes, kit.EmptyState(t, "No models match \""+localFilter+"\"", "Clear the filter to see all catalog entries.", nil))
	} else if card := kit.GroupCard(t, "Model catalog", fmt.Sprintf("%d models", len(catRows)), nil, catRows...); card != nil {
		nodes = append(nodes, card)
	}
	return nodes
}
