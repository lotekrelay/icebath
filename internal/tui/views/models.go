package views

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	proxyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/proxy/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const (
	modelsLocalService = "local-models"
	modelsLocalUnit    = "server"
	modelsFallbacksKey = "agent.fallbacks"
)

type connectTarget struct {
	Provider     string // non-empty when adding credentials to an existing provider
	Spec         string // non-empty when adding a new provider kind
	DisplayName  string
	Mode         string // "key", "token", "env", "cmd", "address"
	DefaultEnv   string
	NeedsAddress bool
	DefaultURL   string
	SignupURL    string
}

type outsideAuthInfo struct {
	Title string
	Body  string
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
	Tone    style.Tone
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
	ProxyKey         string
	Fallbacks        []string
	Local            *llamacppv1.OverviewResponse
	Catalog          []*llamacppv1.Fit
	Retired          []*providerv1.RetiredModel
	Err              string
}

// ModelsViewProps configures the Models & Local Inference Archetype A workbench.
type ModelsViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	Argument   string
	Target     string
	NavSeq     uint64
	RefreshRev int
	OnNavigate func(nav.Route)
	OnSignIn   func(engines.SignInRequest)
	OnNotice   func(string)
}

func modelsIsLoopbackAddr(addr string) bool {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return true
	}
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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
	seqRef := state.UseRef(c, &atomic.Uint64{})
	reloadCancelRef := state.UseRef(c, context.CancelFunc(nil))
	prevProfileRef := state.UseRef(c, shellSnap.Profile)
	data := state.Use(c, storeRef.Current)

	resolveTab := func(sec string) string {
		switch sec {
		case "routing", "fallbacks":
			return "routing"
		case "templates", "add", "add-provider":
			return "templates"
		case "acp", "agents":
			return "acp"
		case "llamacpp", "local", "runtime":
			return "llamacpp"
		case "catalog", "model-catalog":
			return "catalog"
		case "codex", "codex-app":
			return "codex"
		case "media", "images", "videos":
			return "media"
		case "relay", "nemorelay":
			return "relay"
		default:
			return "providers"
		}
	}
	initTab := resolveTab(p.InitialSec)
	selected, setSelected := state.UseState(c, initTab)
	pendingProvFocus, setPendingProvFocus := state.UseState(c, "")
	expanded, setExpanded := state.UseState(c, []string{"grp:providers", "grp:agents", "grp:local"})
	specFilter, setSpecFilter := state.UseState(c, "")
	localFilter, setLocalFilter := state.UseState(c, "")
	expandedProvs, setExpandedProvs := state.UseState(c, map[string]bool{})
	primaryPick, setPrimaryPick := state.UseState(c, "")
	fallbackPick, setFallbackPick := state.UseState(c, "")
	catOpenRepo, setCatOpenRepo := state.UseState(c, "")
	catOpenRepoSeq, setCatOpenRepoSeq := state.UseState[uint64](c, 0)

	// Modals: Direct credential / address connect, Outside auth info, Sign-in proxy, Model guard, Destructive confirm
	connectDlg, setConnectDlg := state.UseState[*connectTarget](c, nil)
	credSecret, setCredSecret := state.UseState(c, "")
	credURL, setCredURL := state.UseState(c, "")
	credTitle, setCredTitle := state.UseState(c, "")
	credBusy, setCredBusy := state.UseState(c, false)
	credErr, setCredErr := state.UseState(c, "")
	outsideDlg, setOutsideDlg := state.UseState[*outsideAuthInfo](c, nil)
	proxyDlgOpen, setProxyDlgOpen := state.UseState(c, false)
	proxyAddrInput, setProxyAddrInput := state.UseState(c, "")
	proxyBusy, setProxyBusy := state.UseState(c, false)
	proxyErr, setProxyErr := state.UseState(c, "")
	guardDlg, setGuardDlg := state.UseState[*guardPending](c, nil)
	confirmDlg, setConfirmDlg := state.UseState[*confirmModelAction](c, nil)
	provDlg, setProvDlg := state.UseState(c, "")
	accDlg, setAccDlg := state.UseState(c, [2]string{}) // provider, account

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

	closeConnect := func() {
		if credBusy {
			return
		}
		setCredSecret("")
		setCredErr("")
		setConnectDlg(nil)
	}

	updateData := func(fn func(*modelsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	notice := func(msg string) {
		if msg = strings.TrimSpace(msg); msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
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
		seq := seqRef.Current.Add(1)
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		muRef.Current.Lock()
		prev := reloadCancelRef.Current
		reloadCancelRef.Current = cancel
		muRef.Current.Unlock()
		if prev != nil {
			prev()
		}

		updateData(func(d *modelsData) {
			d.ProvidersLoading = true
			d.SpecsLoading = true
			d.Err = ""
		})
		go func() {
			defer cancel()

			var wg sync.WaitGroup

			// 1. Configured providers + live cached model lists for every provider
			if svcs.Providers != nil {
				wg.Add(2)
				go func() {
					defer wg.Done()
					provs, err := svcs.Providers.List(bg, &providerv1.ListRequest{})
					if seqRef.Current.Load() != seq || bg.Err() != nil {
						return
					}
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
					// Fetch cached model lists for each enabled provider in parallel so cards show real advertised models.
					var mwg sync.WaitGroup
					for _, pr := range provs.GetProviders() {
						if pr == nil || pr.GetDisabled() || pr.GetName() == "" {
							continue
						}
						pname := pr.GetName()
						mwg.Add(1)
						go func() {
							defer mwg.Done()
							mCtx, mCancel := context.WithTimeout(bg, 10*time.Second)
							defer mCancel()
							mResp, mErr := svcs.Providers.Models(mCtx, &providerv1.ModelsRequest{
								Provider: pname,
								Cached:   true,
							})
							if mErr != nil || mResp == nil || seqRef.Current.Load() != seq || bg.Err() != nil {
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
					if seqRef.Current.Load() != seq || bg.Err() != nil {
						return
					}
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
						if seqRef.Current.Load() != seq || bg.Err() != nil {
							return
						}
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

			// 3. Configured models their provider no longer offers
			if svcs.Providers != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if rr, err := svcs.Providers.Retired(bg, &providerv1.RetiredRequest{}); err == nil && rr != nil {
						if seqRef.Current.Load() != seq || bg.Err() != nil {
							return
						}
						updateData(func(d *modelsData) { d.Retired = rr.GetModels() })
					}
				}()
			}

			// 4. Sign-in proxy status
			if svcs.SignInProxy != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if px, err := svcs.SignInProxy.Status(bg, &proxyv1.StatusRequest{}); err == nil && px != nil {
						if seqRef.Current.Load() != seq || bg.Err() != nil {
							return
						}
						updateData(func(d *modelsData) { d.ProxyStatus = px })
					}
				}()
			}

			// 5. Fallback chain (agent.fallbacks)
			if svcs.Config != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if resp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: modelsFallbacksKey}); err == nil && resp != nil {
						if seqRef.Current.Load() != seq || bg.Err() != nil {
							return
						}
						updateData(func(d *modelsData) { d.Fallbacks = icebath.ValueList(resp.GetSetting().GetValue()) })
					}
				}()
			}

			wg.Wait()
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		if prevProfileRef.Current != shellSnap.Profile {
			prevProfileRef.Current = shellSnap.Profile
			updateData(func(d *modelsData) {
				*d = modelsData{
					Rev:              d.Rev,
					ProvidersLoading: true,
					SpecsLoading:     true,
					LocalLoading:     true,
					CatalogLoading:   true,
					ProviderModels:   map[string]*providerv1.ModelsResponse{},
				}
			})
			setConnectDlg(nil)
			setCredSecret("")
			setCredURL("")
			setCredTitle("")
			setCredBusy(false)
			setCredErr("")
			setOutsideDlg(nil)
			setProxyDlgOpen(false)
			setProxyErr("")
			setGuardDlg(nil)
			setConfirmDlg(nil)
			setProvDlg("")
			setAccDlg([2]string{})
			setExpandedProvs(map[string]bool{})
			if strings.HasPrefix(selected, "prov:") {
				setSelected("providers")
			}
		}
		reloadProviders()
		return func() {
			seqRef.Current.Add(1)
			muRef.Current.Lock()
			cancel := reloadCancelRef.Current
			reloadCancelRef.Current = nil
			muRef.Current.Unlock()
			if cancel != nil {
				cancel()
			}
		}
	}, state.On(p.Runtime, p.RefreshRev, shellSnap.Profile))

	// Decoupled streaming WatchOverview + WatchCatalog for Local models (never blocked by a 20s timeout).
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
		tab := resolveTab(p.InitialSec)
		setSelected(tab)
		tgt := strings.TrimSpace(p.Target)
		if tgt == "signin_proxy" || tgt == "signin-proxy" {
			setProxyAddrInput(data.ProxyStatus.GetAddress())
			setProxyErr("")
			setProxyDlgOpen(true)
			setPendingProvFocus("")
			return nil
		}
		if tab == "providers" {
			want := strings.TrimSpace(p.Argument)
			if want == "" && tgt != "" {
				switch strings.ToLower(tgt) {
				case "providers", "models", "model", "llamacpp", "catalog", "codex", "codex-app":
				default:
					want = tgt
				}
			}
			setPendingProvFocus(want)
		} else {
			setPendingProvFocus("")
		}
		return nil
	}, state.On(p.InitialSec, p.Target, p.Argument, p.NavSeq))

	state.UseEffect(c, func() state.Cleanup {
		want := strings.TrimSpace(pendingProvFocus)
		if want == "" {
			return nil
		}
		if data.Providers != nil {
			for _, pr := range data.Providers.GetProviders() {
				if strings.EqualFold(pr.GetName(), want) ||
					strings.EqualFold(pr.GetSpec(), want) ||
					strings.EqualFold(pr.GetDisplayName(), want) {
					setSelected("prov:" + pr.GetName())
					setSpecFilter("")
					setPendingProvFocus("")
					return nil
				}
			}
		}
		if !data.ProvidersLoading && !data.SpecsLoading {
			setSelected("templates")
			setSpecFilter(want)
			setPendingProvFocus("")
		}
		return nil
	}, state.On(pendingProvFocus, data.ProvidersLoading, data.SpecsLoading, data.Rev))

	svcs := p.Runtime.Services()

	saveProxySettings := func(vals []icebath.SettingValue, consented bool, fallbackNote string) {
		cli := p.Runtime.Client()
		if cli == nil || proxyBusy {
			return
		}
		setProxyBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			res, err := cli.SaveSettings(bg, icebath.SettingsSave{
				Values:    vals,
				Consented: consented,
			})
			setProxyBusy(false)
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			if res != nil && strings.TrimSpace(res.Note) != "" {
				notice(res.Note)
			} else if fallbackNote != "" {
				notice(fallbackNote)
			}
			reloadProviders()
		}()
	}

	// Sign-in proxy enable ALWAYS presents StatusResponse.Notice for explicit user consent first (P0-4).
	toggleSignInProxy := func(next bool, upstream string) {
		if !next {
			saveProxySettings([]icebath.SettingValue{{Key: "signin_proxy.enabled", Value: false}}, false, "Sign-in proxy disabled.")
			return
		}
		noticeText := strings.TrimSpace(data.ProxyStatus.GetNotice())
		if noticeText == "" {
			noticeText = "Your providers' terms govern whether a subscription may be used by other apps. You are responsible for all proxy traffic."
		}
		setConfirmDlg(&confirmModelAction{
			ID:      "signin-proxy-consent",
			Title:   "Enable sign-in proxy?",
			Message: noticeText,
			Label:   "Accept and enable",
			Tone:    style.Primary,
			Run: func() {
				var vals []icebath.SettingValue
				if upstream != "" {
					vals = append(vals, icebath.SettingValue{Key: "signin_proxy.upstream", Value: upstream})
				}
				vals = append(vals, icebath.SettingValue{Key: "signin_proxy.enabled", Value: true})
				saveProxySettings(vals, true, "Sign-in proxy enabled.")
			},
		})
	}

	openProxyDialog := func() {
		updateData(func(d *modelsData) { d.ProxyKey = "" })
		setProxyAddrInput(data.ProxyStatus.GetAddress())
		setProxyErr("")
		setProxyDlgOpen(true)
	}

	closeProxyDialog := func() {
		updateData(func(d *modelsData) { d.ProxyKey = "" })
		setProxyErr("")
		setProxyDlgOpen(false)
	}

	saveFallbacks := func(edit func([]string) []string, okMsg string) {
		cli := p.Runtime.Client()
		if svcs == nil || svcs.Config == nil || cli == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			curResp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: modelsFallbacksKey})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			cur := icebath.ValueList(curResp.GetSetting().GetValue())
			next := edit(slices.Clone(cur))
			res, err := cli.SaveSettings(bg, icebath.SettingsSave{
				Values: []icebath.SettingValue{{Key: modelsFallbacksKey, Value: next}},
			})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			if res != nil && strings.TrimSpace(res.Note) != "" {
				notice(res.Note)
			} else if okMsg != "" {
				notice(okMsg)
			}
			updateData(func(d *modelsData) { d.Fallbacks = next })
		}()
	}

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
				notice(rt.DescribeError(err).Message)
				return
			}
			p.Runtime.RefreshProviders()
			msg := strings.TrimSpace(resp.GetSaid())
			if msg == "" {
				if mdl != "" {
					msg = "Active model: " + mdl
				} else {
					msg = "Primary provider set to " + displayTitle
				}
			}
			notice(msg)
			reloadProviders()
		}()
	}

	// providerChanged shows the provider a call returned at once, then reloads the list.
	providerChanged := func(from string, updated *providerv1.Provider) {
		if updated != nil {
			updateData(func(d *modelsData) {
				next := &providerv1.ListResponse{
					PrimaryProvider: d.Providers.GetPrimaryProvider(),
					PrimaryModel:    d.Providers.GetPrimaryModel(),
				}
				for _, pr := range d.Providers.GetProviders() {
					if pr.GetName() == from {
						pr = updated
					}
					next.Providers = append(next.Providers, pr)
				}
				d.Providers = next
			})
			if to := updated.GetName(); to != from {
				setProvDlg(to)
				if selected == "prov:"+from {
					setSelected("prov:" + to)
				}
			}
		}
		p.Runtime.RefreshProviders()
		reloadProviders()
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
				notice(rt.DescribeError(err).Message)
				return
			}
			if gResp != nil && gResp.GetNever() {
				msg := strings.TrimSpace(gResp.GetText())
				if msg == "" {
					msg = "This model is blocked by profile guards."
				}
				notice(msg)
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

	// buildAuthSplit honors server capability flags + SignInService methods (including provider-specific API-key plans,
	// key_env, key_cmd, Method.Outside, Method.ReadsComputer, Method.Through, Method.Browser).
	buildAuthSplit := func(
		btnID string,
		primary bool,
		subjectKind, subjectName, displayName string,
		signsIn bool,
		keyed bool,
		keyEnv []string,
		needsAddr bool,
		defaultURL string,
		signupURL string,
		skipsCreds bool,
	) element.Node {
		methods := data.SignInMethods[subjectKind+":"+subjectName]

		var oauthMethod *signinv1.Method
		var extraMethods []*signinv1.Method
		for _, m := range methods {
			if m == nil || m.GetName() == "" {
				continue
			}
			mName := strings.ToLower(strings.TrimSpace(m.GetName()))
			mType := strings.ToLower(strings.TrimSpace(m.GetType()))
			// Skip only the generic single-field built-ins because connectDlg handles API key, env var, and key command.
			// Keep provider-specific API-key plans (e.g. Alibaba Coding Plan / Token Plan) and route them through SignInService.
			if mName == "api-key" || mType == "api-key" || mName == "key-env" || mType == "key-env" {
				continue
			}
			if oauthMethod == nil && !m.GetOutside() && m.GetKind() == signinv1.MethodKind_METHOD_KIND_SIGN_IN && !m.GetReadsComputer() {
				oauthMethod = m
				continue
			}
			extraMethods = append(extraMethods, m)
		}

		formatAuthLabel := func(m *signinv1.Method) string {
			raw := strings.TrimSpace(m.GetTitle())
			if raw == "" {
				raw = m.GetName()
			}
			low := strings.ToLower(raw)
			isLocal := m.GetReadsComputer() || strings.Contains(low, "on the icebath computer") || strings.Contains(low, "this computer")
			switch {
			case strings.Contains(low, "claude code") && isLocal:
				return "Claude Code (local)"
			case strings.Contains(low, "codex") && isLocal:
				return "Codex CLI (local)"
			}
			cleaned := raw
			for _, suffix := range []string{" sign-in on the icebath computer", " on the icebath computer", " on this computer"} {
				if idx := strings.Index(strings.ToLower(cleaned), suffix); idx > 0 {
					cleaned = strings.TrimSpace(cleaned[:idx])
				}
			}
			if isLocal && !strings.Contains(strings.ToLower(cleaned), "(local)") {
				return cleaned + " (local)"
			}
			return cleaned
		}

		runMethod := func(m *signinv1.Method, fallbackTitle string) {
			if m != nil && m.GetOutside() {
				body := strings.TrimSpace(m.GetElsewhere())
				if body == "" {
					body = strings.TrimSpace(m.GetAbout())
				}
				if body == "" {
					body = "Sign in outside icebath and then refresh providers."
				}
				setOutsideDlg(&outsideAuthInfo{
					Title: modelsFirstNonEmpty(m.GetTitle(), displayName),
					Body:  body,
				})
				return
			}
			if p.OnSignIn != nil {
				methodName := ""
				title := fallbackTitle
				if m != nil {
					methodName = m.GetName()
					if title == "" {
						title = m.GetTitle()
					}
				}
				p.OnSignIn(engines.SignInRequest{
					Kind:   subjectKind,
					Name:   subjectName,
					Method: methodName,
					Title:  title,
				})
			}
		}

		defaultEnv := ""
		if len(keyEnv) > 0 {
			defaultEnv = keyEnv[0]
		}
		makeConnect := func(mode string) func() {
			return func() {
				tgt := connectTarget{
					DisplayName:  displayName,
					Mode:         mode,
					DefaultEnv:   defaultEnv,
					NeedsAddress: needsAddr,
					DefaultURL:   defaultURL,
					SignupURL:    signupURL,
				}
				if subjectKind == icebath.SignInProvider {
					tgt.Provider = subjectName
				} else {
					tgt.Spec = subjectName
				}
				openConnect(tgt)
			}
		}

		appendKeyOptions := func(opts []kit.SplitOption, includeAPIKey bool) []kit.SplitOption {
			if !keyed {
				return opts
			}
			divFirst := len(opts) > 0
			if includeAPIKey {
				opts = append(opts, kit.SplitOption{ID: "api-key", Label: "Add API key", DividerBefore: divFirst, Run: makeConnect("key")})
				divFirst = false
			}
			opts = append(opts,
				kit.SplitOption{ID: "key-env", Label: "Use environment variable", DividerBefore: divFirst, Run: makeConnect("env")},
				kit.SplitOption{ID: "key-cmd", Label: "Use key command", Run: makeConnect("cmd")},
			)
			return opts
		}

		hasOAuth := signsIn || oauthMethod != nil
		var defaultLabel string
		var onDefault func()
		var opts []kit.SplitOption

		switch {
		case (skipsCreds || (!keyed && !hasOAuth && len(extraMethods) == 0)) && subjectKind == icebath.SignInProviderKind:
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
							notice(rt.DescribeError(err).Message)
							return
						}
						p.Runtime.RefreshProviders()
						notice("Added provider " + displayName)
						reloadProviders()
					}()
				}
			}
			opts = appendKeyOptions(opts, true)

		case hasOAuth:
			defaultLabel = "Sign in"
			oauthLbl := "Sign in with browser"
			if oauthMethod != nil {
				oauthLbl = formatAuthLabel(oauthMethod)
			}
			onDefault = func() { runMethod(oauthMethod, "") }
			opts = append(opts, kit.SplitOption{ID: "oauth", Label: oauthLbl, Run: onDefault})
			for _, m := range extraMethods {
				meth := m
				lbl := formatAuthLabel(meth)
				opts = append(opts, kit.SplitOption{
					ID:    "m-" + meth.GetName(),
					Label: lbl,
					Run:   func() { runMethod(meth, lbl) },
				})
			}
			opts = appendKeyOptions(opts, true)

		default:
			defaultLabel = "Add API key"
			onDefault = makeConnect("key")
			for _, m := range extraMethods {
				meth := m
				lbl := formatAuthLabel(meth)
				opts = append(opts, kit.SplitOption{
					ID:    "m-" + meth.GetName(),
					Label: lbl,
					Run:   func() { runMethod(meth, lbl) },
				})
			}
			opts = appendKeyOptions(opts, false)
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

	// Separate configured model providers from ACP coding agents cleanly.
	var cfgProvs, modelProvs, acpProvs []*providerv1.Provider
	primaryProv := ""
	primaryModel := ""
	if data.Providers != nil {
		primaryProv = data.Providers.GetPrimaryProvider()
		primaryModel = data.Providers.GetPrimaryModel()
		cfgProvs = data.Providers.GetProviders()
		for _, pr := range cfgProvs {
			if strings.EqualFold(pr.GetApiMode(), "acp") {
				acpProvs = append(acpProvs, pr)
			} else {
				modelProvs = append(modelProvs, pr)
			}
		}
	}

	// Helper to collect ready provider/model choices for Routing selectors.
	collectModelChoices := func(excludePrimary bool) []component.Choice[string] {
		var opts []component.Choice[string]
		seen := map[string]bool{}
		for _, pr := range cfgProvs {
			if pr.GetDisabled() || !pr.GetReady() {
				continue
			}
			pname := pr.GetName()
			var mlist []string
			if mr := data.ProviderModels[pname]; mr != nil {
				mlist = mr.GetModels()
			}
			if len(mlist) == 0 {
				mlist = slices.DeleteFunc(slices.Clone(pr.GetModels()), func(m string) bool { return m == "@none" })
			}
			if len(mlist) == 0 && pr.GetDefaultModel() != "" {
				mlist = []string{pr.GetDefaultModel()}
			}
			for _, m := range mlist {
				ref := pname + "/" + m
				if seen[ref] || (excludePrimary && pname == primaryProv && m == primaryModel) {
					continue
				}
				seen[ref] = true
				opts = append(opts, component.Choice[string]{Item: component.Item{Label: ref}, Value: ref})
			}
		}
		return opts
	}

	// Helper to render one dedicated Provider Instance view (used ONLY for prov:<name>).
	renderProviderInstance := func(prov *providerv1.Provider) []element.Node {
		pname := prov.GetName()
		isPrimary := pname == primaryProv
		title := prov.GetDisplayName()
		if title == "" {
			title = pname
		}
		var acts []element.Node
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
			prov.GetSignupUrl(),
			false,
		))
		if svcs != nil && svcs.Providers != nil {
			acts = append(acts, kit.SecondaryBtn("prov-cfg-"+pname, "Settings", style.ToneAuto, func() { setProvDlg(pname) }))
			acts = append(acts, kit.SecondaryBtn("prov-rm-"+pname, "Remove", style.Danger, func() {
				setConfirmDlg(&confirmModelAction{
					ID:      "prov-rm-confirm-" + pname,
					Title:   "Remove " + title + "?",
					Message: "Removes the provider, its saved accounts, and references in settings.",
					Label:   "Remove",
					Run: func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							resp, err := svcs.Providers.Remove(bg, &providerv1.RemoveRequest{Provider: pname})
							if err != nil {
								notice(rt.DescribeError(err).Message)
								return
							}
							p.Runtime.RefreshProviders()
							msg := strings.TrimSpace(resp.GetSaid())
							if msg == "" {
								msg = "Removed " + title
							}
							notice(msg)
							setSelected("providers")
							reloadProviders()
						}()
					},
				})
			}))
			acts = append(acts, component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "prov-en-" + pname, Tooltip: "Enable or disable " + title},
					Value: state.Bind(!prov.GetDisabled(), func(enabled bool) {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							if _, err := svcs.Providers.SetEnabled(bg, &providerv1.SetEnabledRequest{Provider: pname, On: enabled}); err != nil {
								notice(rt.DescribeError(err).Message)
								return
							}
							p.Runtime.RefreshProviders()
							reloadProviders()
						}()
					}),
				},
			}))
		}

		sub := strings.TrimSpace(prov.GetBaseUrl())
		if sub == "" {
			sub = strings.TrimSpace(prov.GetStanding())
		}
		var nodes []element.Node
		nodes = append(nodes, kit.SectionHead(t, title, sub, acts...))

		if !prov.GetReady() && !prov.GetDisabled() {
			var warnLines []element.Node
			if why := strings.TrimSpace(prov.GetWhy()); why != "" {
				warnLines = append(warnLines, component.Text(why, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
			}
			if instead := strings.TrimSpace(prov.GetInstead()); instead != "" {
				warnLines = append(warnLines, component.Text(instead, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			if su := strings.TrimSpace(prov.GetSignupUrl()); su != "" {
				warnLines = append(warnLines, component.Text("API keys: "+su, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			if len(warnLines) > 0 {
				nodes = append(nodes, kit.TintPanel(t, style.Warning, 2, 0, warnLines...))
			}
		}

		// 1. Accounts card
		var accRows []element.Node
		if accounts := prov.GetAccounts(); len(accounts) > 0 {
			for _, acc := range accounts {
				ac := acc
				accTitle := modelsFirstNonEmpty(ac.GetTitle(), ac.GetIdentity(), ac.GetName())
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
								notice(rt.DescribeError(err).Message)
								return
							}
							reloadProviders()
						}()
					}))
				}
				if svcs != nil && svcs.Providers != nil {
					accName := ac.GetName()
					accActs = append(accActs, kit.SecondaryBtn("acc-cfg-"+pname+"-"+accName, "Settings", style.ToneAuto, func() {
						setAccDlg([2]string{pname, accName})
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
									resp, err := svcs.Providers.RemoveAccount(bg, &providerv1.RemoveAccountRequest{Provider: pname, Account: accName})
									if err != nil {
										notice(rt.DescribeError(err).Message)
										return
									}
									notice(modelsRemoveAccountMsg(accTitle, resp))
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
				accRows = append(accRows, kit.DotListRow(t, accDot, accTitle, accMeta, accDesc, accActs...))
			}
		} else {
			accRows = append(accRows, component.Text(modelsFirstNonEmpty(prov.GetStanding(), "No saved accounts on this provider."), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if card := kit.GroupCard(t, "Accounts", "", nil, accRows...); card != nil {
			nodes = append(nodes, card)
		}

		// 2. Sign-in proxy card (ONLY for providers that register an upstream)
		if px := data.ProxyStatus; px != nil {
			var pxRows []element.Node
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
				pxControls := component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
					kit.SecondaryBtn("prov-proxy-cfg-"+pname, "Configure", style.ToneAuto, openProxyDialog),
					component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "prov-proxy-" + pname, Disabled: proxyBusy},
							Value: state.Bind(px.GetEnabled(), func(next bool) {
								toggleSignInProxy(next, upName)
							}),
						},
					}),
				)
				pxRows = append(pxRows, kit.SettingRow(t, "Sign-in proxy", pxMeta, pxDesc, pxControls, false))
			}
			if card := kit.GroupCard(t, "Sign-in proxy", "", nil, pxRows...); card != nil {
				nodes = append(nodes, card)
			}
		}

		// 3. Models offered by this provider (cleanly separated card)
		if !prov.GetDisabled() {
			var allModels []string
			var unlisted string
			if mr := data.ProviderModels[pname]; mr != nil {
				allModels = mr.GetModels()
				unlisted = strings.TrimSpace(mr.GetUnlisted())
			}
			if len(allModels) == 0 {
				allModels = slices.DeleteFunc(slices.Clone(prov.GetModels()), func(m string) bool { return m == "@none" })
			}
			if len(allModels) == 0 && prov.GetDefaultModel() != "" {
				allModels = []string{prov.GetDefaultModel()}
			}
			var mdlRows []element.Node
			if len(allModels) > 0 {
				showAll := expandedProvs[pname]
				shown := allModels
				if !showAll && len(shown) > 12 {
					shown = shown[:12]
				}
				var modelTags []element.Node
				for _, m := range shown {
					mdl := m
					tone := style.Neutral
					fg := t.FG
					if isPrimary && mdl == primaryModel {
						tone = style.Primary
						fg = t.Primary
					}
					mdlTip := "Click to set as default model"
					if isPrimary && mdl == primaryModel {
						mdlTip = "Current default model"
					}
					modelTags = append(modelTags, component.Box(component.Props{
						ID:         "mdl-" + pname + "-" + mdl,
						Label:      mdl,
						Tooltip:    mdlTip,
						Role:       "button",
						Material:   style.Tint,
						Tone:       tone,
						Padding:    style.XY(1, 0),
						FlexShrink: style.Off,
						MouseShape: style.MouseShapePointer,
						When: style.When{
							style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
						},
						OnClick: func(*event.MouseEvent) {
							if prov.GetReady() {
								requestSetPrimary(pname, mdl, pname+"/"+mdl)
							}
						},
					}, component.Text(mdl, style.Style{FG: fg, TextWrap: style.WrapNone})))
				}
				if len(allModels) > 12 {
					toggleLabel := fmt.Sprintf("+%d more", len(allModels)-12)
					if showAll {
						toggleLabel = "Show fewer"
					}
					modelTags = append(modelTags, kit.PlainBtn("mdl-more-"+pname, toggleLabel, t.Primary, false, func() {
						next := make(map[string]bool, len(expandedProvs)+1)
						for k, v := range expandedProvs {
							next[k] = v
						}
						next[pname] = !showAll
						setExpandedProvs(next)
					}))
				}
				mdlRows = append(mdlRows, component.Row(component.Props{Gap: 1, FlexWrap: style.On}, modelTags...))
			} else if unlisted != "" {
				mdlRows = append(mdlRows, component.Text(unlisted, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			} else if prov.GetReady() {
				mdlRows = append(mdlRows, component.Text("No models listed yet.", style.Style{FG: t.FGSecondary}))
			} else {
				mdlRows = append(mdlRows, component.Text("Connect an account to list models.", style.Style{FG: t.FGSecondary}))
			}
			var mdlHeadActs []element.Node
			mdlHeadActs = append(mdlHeadActs, kit.SecondaryBtn("mdl-routing-"+pname, "Model routing", style.ToneAuto, func() { setSelected("routing") }))
			if svcs != nil && svcs.Providers != nil && prov.GetReady() {
				mdlHeadActs = append(mdlHeadActs, kit.SecondaryBtn("mdl-refresh-"+pname, "Refresh", style.ToneAuto, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
						defer cancel()
						mResp, mErr := svcs.Providers.Models(bg, &providerv1.ModelsRequest{Provider: pname, Refresh: true})
						if mErr != nil {
							notice(rt.DescribeError(mErr).Message)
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
				}))
			}
			mdlHeadRight := component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, mdlHeadActs...)
			if card := kit.GroupCard(t, "Offered models", "Models exposed by this provider instance", mdlHeadRight, mdlRows...); card != nil {
				nodes = append(nodes, card)
			}
		}

		// Retired models belonging to this provider
		var provRetired []element.Node
		for i, rm := range data.Retired {
			if rm.GetProvider() != pname {
				continue
			}
			provRetired = append(provRetired, renderRetiredModel(t, p, data, i, rm, reloadProviders))
		}
		if card := kit.GroupCard(t, "Retired models", "", nil, provRetired...); card != nil {
			nodes = append(nodes, card)
		}
		return nodes
	}

	switch {
	case selected == "llamacpp":
		rightNodes = append(rightNodes, renderLocalRuntime(t, p, data, setConfirmDlg, reloadProviders)...)
		rightNodes = append(rightNodes, LocalServersPanel(LocalServersPanelProps{
			Runtime:   p.Runtime,
			OnConnect: openConnect,
			OnChanged: reloadProviders,
			OnNotice:  p.OnNotice,
		}))

	case selected == "catalog":
		rightNodes = append(rightNodes, renderModelCatalog(t, p, data, localFilter, setLocalFilter, catOpenRepo, catOpenRepoSeq, func(repo string) {
			setCatOpenRepo(repo)
			setCatOpenRepoSeq(catOpenRepoSeq + 1)
		})...)

	case selected == "codex":
		rightNodes = append(rightNodes, CodexPanel(CodexPanelProps{
			Runtime:    p.Runtime,
			RefreshRev: p.RefreshRev,
			OnNavigate: p.OnNavigate,
			OnChanged:  reloadProviders,
			OnConfirm:  setConfirmDlg,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		}))

	case selected == "routing":
		rightNodes = append(rightNodes, kit.SectionHead(t, "Model routing", "Default model and fallback order",
			kit.SecondaryBtn("prov-refresh", "Refresh", style.ToneAuto, reloadProviders),
		))
		if data.ProvidersLoading && data.Providers == nil {
			rightNodes = append(rightNodes, kit.LoadingRow(t, "Loading models..."))
			break
		}
		// 1. Primary model selector card
		allPrimaryOpts := collectModelChoices(false)
		curPrimaryRef := ""
		if primaryProv != "" && primaryModel != "" {
			curPrimaryRef = primaryProv + "/" + primaryModel
		}
		primDot := t.Warning
		primTitle := "No primary model selected"
		primDesc := "Connect a provider and choose a model for new chat sessions."
		if curPrimaryRef != "" {
			primDot = t.Success
			primTitle = curPrimaryRef
			primDesc = "Default model used when starting a new session."
		}
		applyPrimaryRef := func(ref string) {
			ref = strings.TrimSpace(ref)
			provPart, mdlPart, ok := strings.Cut(ref, "/")
			if !ok || provPart == "" || mdlPart == "" {
				return
			}
			provTitle := provPart
			for _, pr := range cfgProvs {
				if pr.GetName() == provPart && pr.GetDisplayName() != "" {
					provTitle = pr.GetDisplayName()
					break
				}
			}
			requestSetPrimary(provPart, mdlPart, provTitle)
			setPrimaryPick("")
		}
		var primaryRows []element.Node
		primaryRows = append(primaryRows, kit.DotListRow(t, primDot, primTitle, "", primDesc))
		if len(allPrimaryOpts) > 0 {
			primaryRows = append(primaryRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "models-primary-select", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						Value: state.Bind(primaryPick, setPrimaryPick),
					},
					Choices: component.Choices[string]{
						Options: allPrimaryOpts,
						Filter:  component.Filter{Show: true, Placeholder: "Search provider/model..."},
					},
					Placeholder: "Choose primary model...",
				}),
				kit.MarkTall(component.Button(component.ButtonProps{
					Props: component.Props{
						ID:         "models-primary-set",
						Label:      "Set primary",
						Material:   style.Solid,
						Tone:       style.Primary,
						Disabled:   strings.TrimSpace(primaryPick) == "",
						FlexShrink: style.Off,
						OnClick: func(*event.MouseEvent) {
							if strings.TrimSpace(primaryPick) != "" {
								applyPrimaryRef(primaryPick)
							}
						},
					},
				})),
			))
		} else {
			primaryRows = append(primaryRows, kit.ListRow(t, "No ready models", "", "Add and connect a provider first.",
				kit.PrimaryBtn("models-routing-add-prov", "Add provider", style.Primary, func() { setSelected("templates") }),
			))
		}
		if card := kit.GroupCard(t, "Primary model", "", nil, primaryRows...); card != nil {
			rightNodes = append(rightNodes, card)
		}

		// 2. Fallback models chain
		if svcs != nil && svcs.Config != nil && len(cfgProvs) > 0 {
			fbOpts := collectModelChoices(true)
			addFallback := func(ref string) {
				ref = strings.TrimSpace(ref)
				if ref == "" {
					return
				}
				saveFallbacks(func(cur []string) []string {
					if slices.Contains(cur, ref) {
						return cur
					}
					return append(cur, ref)
				}, "Added fallback "+ref)
				setFallbackPick("")
			}
			var fbRows []element.Node
			for i, fb := range data.Fallbacks {
				idx := i
				ref := fb
				var btns []element.Node
				if idx > 0 {
					btns = append(btns, kit.SecondaryBtn(fmt.Sprintf("models-fb-up-%d", idx), "Up", style.ToneAuto, func() {
						saveFallbacks(func(cur []string) []string {
							if idx > 0 && idx < len(cur) {
								cur[idx-1], cur[idx] = cur[idx], cur[idx-1]
							}
							return cur
						}, "")
					}))
				}
				if idx < len(data.Fallbacks)-1 {
					btns = append(btns, kit.SecondaryBtn(fmt.Sprintf("models-fb-down-%d", idx), "Down", style.ToneAuto, func() {
						saveFallbacks(func(cur []string) []string {
							if idx >= 0 && idx+1 < len(cur) {
								cur[idx], cur[idx+1] = cur[idx+1], cur[idx]
							}
							return cur
						}, "")
					}))
				}
				btns = append(btns, kit.SecondaryBtn(fmt.Sprintf("models-fb-rm-%d", idx), "Remove", style.ToneAuto, func() {
					saveFallbacks(func(cur []string) []string {
						return slices.DeleteFunc(cur, func(x string) bool { return x == ref })
					}, "Removed fallback "+ref)
				}))
				fbRows = append(fbRows, kit.ListRow(t, ref, fmt.Sprintf("Fallback #%d", idx+1), "", btns...))
			}
			fbRows = append(fbRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "models-fb-select", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						Value: state.Bind(fallbackPick, setFallbackPick),
					},
					Choices: component.Choices[string]{
						Options:  fbOpts,
						Filter:   component.Filter{Show: true, Placeholder: "Pick or type provider/model..."},
						OnCustom: func(q string) { addFallback(q) },
					},
					Placeholder: "Add fallback model...",
				}),
				kit.MarkTall(component.Button(component.ButtonProps{
					Props: component.Props{
						ID:         "models-fb-add",
						Label:      "+ Add",
						Material:   style.Tint,
						Tone:       style.Primary,
						Disabled:   strings.TrimSpace(fallbackPick) == "",
						FlexShrink: style.Off,
						OnClick: func(*event.MouseEvent) {
							if strings.TrimSpace(fallbackPick) != "" {
								addFallback(fallbackPick)
							}
						},
					},
				})),
			))
			var fbHeaderRight element.Node
			if p.OnNavigate != nil {
				fbHeaderRight = kit.SecondaryBtn("models-fb-settings", "Settings", style.ToneAuto, func() {
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: modelsFallbacksKey})
				})
			}
			fbSub := "Tried in order if the primary model fails or hits a rate limit"
			if len(data.Fallbacks) > 0 {
				fbSub = kit.Plural(len(data.Fallbacks), "fallback", "fallbacks")
			}
			if card := kit.GroupCard(t, "Fallback models", fbSub, fbHeaderRight, fbRows...); card != nil {
				rightNodes = append(rightNodes, card)
			}
		}

		// 3. Retired models
		var retiredRows []element.Node
		for i, rm := range data.Retired {
			retiredRows = append(retiredRows, renderRetiredModel(t, p, data, i, rm, reloadProviders))
		}
		if len(retiredRows) > 0 {
			var retiredRight element.Node
			if svcs != nil && svcs.Providers != nil {
				retiredRight = kit.SecondaryBtn("retired-refresh", "Check again", style.ToneAuto, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
						defer cancel()
						rr, err := svcs.Providers.Retired(bg, &providerv1.RetiredRequest{Refresh: true})
						if err != nil {
							notice(rt.DescribeError(err).Message)
							return
						}
						updateData(func(d *modelsData) { d.Retired = rr.GetModels() })
						notice("Checked retired models.")
					}()
				})
			}
			if card := kit.GroupCard(t, "Retired models", "", retiredRight, retiredRows...); card != nil {
				rightNodes = append(rightNodes, card)
			}
		}

	case selected == "acp":
		rightNodes = append(rightNodes, kit.SectionHead(t, "Coding agents (ACP)", "External local coding agents",
			kit.SecondaryBtn("prov-refresh", "Refresh", style.ToneAuto, reloadProviders),
		))
		if (data.ProvidersLoading || data.SpecsLoading) && data.Providers == nil && len(data.Specs) == 0 {
			rightNodes = append(rightNodes, kit.LoadingRow(t, "Loading coding agents..."))
			break
		}
		if len(acpProvs) > 0 {
			var rows []element.Node
			for _, pr := range acpProvs {
				prov := pr
				pname := prov.GetName()
				title := modelsFirstNonEmpty(prov.GetDisplayName(), pname)
				dot := t.FGDisabled
				if !prov.GetDisabled() {
					if prov.GetReady() {
						dot = t.Success
					} else {
						dot = t.Warning
					}
				}
				desc := modelsFirstNonEmpty(prov.GetStanding(), prov.GetWhy(), prov.GetDescription())
				rows = append(rows, kit.DotListRow(t, dot, title, prov.GetState(), desc,
					kit.SecondaryBtn("prov-open-"+pname, "Open", style.ToneAuto, func() { setSelected("prov:" + pname) }),
					kit.SecondaryBtn("prov-cfg-"+pname, "Settings", style.ToneAuto, func() { setProvDlg(pname) }),
				))
			}
			if card := kit.GroupCard(t, "Configured coding agents", "", nil, rows...); card != nil {
				rightNodes = append(rightNodes, card)
			}
		}
		var acpSpecRows []element.Node
		for _, sp := range data.Specs {
			spec := sp
			if !spec.GetUsable() || !strings.EqualFold(spec.GetApiMode(), "acp") {
				continue
			}
			title := modelsFirstNonEmpty(spec.GetDisplayName(), spec.GetName())
			act := buildAuthSplit(
				"spec-signin-"+spec.GetName(),
				true,
				icebath.SignInProviderKind,
				spec.GetName(),
				title,
				spec.GetSignsIn(),
				false,
				spec.GetKeyEnv(),
				spec.GetNeedsAddress(),
				"",
				spec.GetSignupUrl(),
				true,
			)
			acpSpecRows = append(acpSpecRows, kit.ListRow(t, title, "", strings.TrimSpace(spec.GetDescription()), act))
		}
		if card := kit.GroupCard(t, "Add coding agent", "", nil, acpSpecRows...); card != nil {
			rightNodes = append(rightNodes, card)
		} else if len(acpProvs) == 0 {
			rightNodes = append(rightNodes, kit.EmptyState(t, "No ACP coding agents available", "Install an ACP-compatible agent binary to add it here.", nil))
		}

	case selected == "templates":
		rightNodes = append(rightNodes, kit.SectionHead(t, "Add provider", "Choose a provider template to connect an API key or account",
			kit.SecondaryBtn("prov-refresh", "Refresh", style.ToneAuto, reloadProviders),
		))
		if data.SpecsLoading && len(data.Specs) == 0 {
			rightNodes = append(rightNodes, kit.LoadingRow(t, "Loading provider templates..."))
			break
		}
		usableTemplates := 0
		for _, sp := range data.Specs {
			if sp.GetUsable() && !strings.EqualFold(sp.GetApiMode(), "acp") {
				usableTemplates++
			}
		}
		var filterRowItems []element.Node
		filterRowItems = append(filterRowItems, component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "models-spec-filter", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					Value: state.Bind(specFilter, setSpecFilter),
				},
				Placeholder: fmt.Sprintf("Filter %s...", kit.Plural(usableTemplates, "provider template", "provider templates")),
			},
			Prefix: "⌕ ",
		}))
		if data.SpecsLoading {
			filterRowItems = append(filterRowItems, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
		}
		rightNodes = append(rightNodes, component.Row(component.Props{
			Width:      style.Full,
			Gap:        1,
			AlignItems: style.Center,
			FlexShrink: style.Off,
		}, filterRowItems...))
		q := strings.ToLower(strings.TrimSpace(specFilter))

		configuredBySpec := map[string]*providerv1.Provider{}
		for _, pr := range modelProvs {
			configuredBySpec[strings.ToLower(strings.TrimSpace(pr.GetName()))] = pr
			if sp := strings.ToLower(strings.TrimSpace(pr.GetSpec())); sp != "" {
				configuredBySpec[sp] = pr
			}
		}
		type specBucket struct {
			title string
			rows  []element.Node
		}
		var buckets []*specBucket
		bucketByTitle := map[string]*specBucket{}
		for _, sp := range data.Specs {
			spec := sp
			if !spec.GetUsable() || strings.EqualFold(spec.GetApiMode(), "acp") {
				continue
			}
			title := modelsFirstNonEmpty(spec.GetDisplayName(), spec.GetName())
			if q != "" && !strings.Contains(strings.ToLower(title+" "+spec.GetName()+" "+spec.GetDescription()+" "+strings.Join(spec.GetAliases(), " ")), q) {
				continue
			}
			existing := configuredBySpec[strings.ToLower(strings.TrimSpace(spec.GetName()))]
			var rowActs []element.Node
			specMeta := ""
			if src := strings.TrimSpace(spec.GetDetectedSource()); src != "" {
				specMeta = "Detected: " + src
			}
			if existing != nil {
				exName := existing.GetName()
				if specMeta != "" {
					specMeta += " · Configured"
				} else {
					specMeta = "Configured"
				}
				rowActs = append(rowActs, kit.SecondaryBtn("spec-open-"+spec.GetName(), "Open", style.ToneAuto, func() {
					setSelected("prov:" + exName)
				}))
			}
			if existing == nil || spec.GetOwn() {
				rowActs = append(rowActs, buildAuthSplit(
					"spec-signin-"+spec.GetName(),
					existing == nil,
					icebath.SignInProviderKind,
					spec.GetName(),
					title,
					spec.GetSignsIn(),
					spec.GetKeyed(),
					spec.GetKeyEnv(),
					spec.GetNeedsAddress(),
					"",
					spec.GetSignupUrl(),
					spec.GetSkipsCredentials(),
				))
			}
			row := kit.ListRow(t, title, specMeta, strings.TrimSpace(spec.GetDescription()), rowActs...)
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
				if card := kit.GroupCard(t, b.title, "", nil, b.rows...); card != nil {
					rightNodes = append(rightNodes, card)
				}
			}
		} else if q != "" {
			rightNodes = append(rightNodes, kit.EmptyState(t, "No templates match \""+specFilter+"\"", "Clear the filter to see all provider templates.", nil))
		} else {
			rightNodes = append(rightNodes, kit.EmptyState(t, "No provider templates reported", "Refresh to query available provider templates.", kit.SecondaryBtn("specs-refresh-empty", "Refresh", style.ToneAuto, reloadProviders)))
		}

	case strings.HasPrefix(selected, "prov:"):
		focusProv := strings.TrimPrefix(selected, "prov:")
		var target *providerv1.Provider
		for _, pr := range cfgProvs {
			if pr.GetName() == focusProv {
				target = pr
				break
			}
		}
		if target == nil {
			if data.ProvidersLoading && data.Providers == nil {
				rightNodes = append(rightNodes, kit.LoadingRow(t, "Loading provider..."))
			} else {
				rightNodes = append(rightNodes, kit.EmptyState(t, "Provider not found", "This provider may have been removed or renamed.",
					kit.SecondaryBtn("prov-back-list", "Back to providers", style.ToneAuto, func() { setSelected("providers") }),
				))
			}
		} else {
			rightNodes = append(rightNodes, renderProviderInstance(target)...)
		}

	default:
		// Providers -> Configured: clean compact summary of configured model provider instances ONLY
		// (zero inline model chip walls, zero inline account lists, zero 60 provider templates dumped below!).
		var provHeadActs []element.Node
		if svcs != nil && svcs.SignInProxy != nil {
			pxLbl := "Sign-in proxy"
			if data.ProxyStatus != nil && data.ProxyStatus.GetListening() {
				pxLbl = "Sign-in proxy · on"
			}
			provHeadActs = append(provHeadActs, kit.SecondaryBtn("models-proxy-btn", pxLbl, style.ToneAuto, openProxyDialog))
		}
		provHeadActs = append(provHeadActs, kit.PrimaryBtn("models-add-prov", "+ Add provider", style.Primary, func() { setSelected("templates") }))
		provHeadActs = append(provHeadActs, kit.SecondaryBtn("prov-refresh", "Refresh", style.ToneAuto, reloadProviders))
		provSub := "Manage connected model providers"
		if len(modelProvs) > 0 {
			provSub = fmt.Sprintf("%s configured", kit.Plural(len(modelProvs), "provider", "providers"))
		}
		rightNodes = append(rightNodes, kit.SectionHead(t, "Configured providers", provSub, provHeadActs...))

		if data.ProvidersLoading && data.Providers == nil {
			rightNodes = append(rightNodes, kit.LoadingRow(t, "Loading providers..."))
			break
		}

		if len(modelProvs) == 0 {
			rightNodes = append(rightNodes, kit.EmptyState(t,
				"No providers configured yet",
				"Pick a provider template to connect an API key or sign in with an account.",
				kit.PrimaryBtn("models-empty-add", "Browse provider templates", style.Primary, func() { setSelected("templates") }),
			))
			break
		}

		if primaryModel != "" {
			rightNodes = append(rightNodes, kit.TintBar(t, style.Primary, 2,
				component.Text("Primary model: "+primaryProv+" / "+primaryModel, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
				kit.SecondaryBtn("models-open-routing", "Routing", style.ToneAuto, func() { setSelected("routing") }),
			))
		}

		var rows []element.Node
		for _, pr := range modelProvs {
			prov := pr
			pname := prov.GetName()
			title := modelsFirstNonEmpty(prov.GetDisplayName(), pname)
			dot := t.FGDisabled
			if !prov.GetDisabled() {
				if prov.GetReady() {
					dot = t.Success
				} else {
					dot = t.Warning
				}
			}
			var metaParts []string
			if nAcc := len(prov.GetAccounts()); nAcc > 0 {
				metaParts = append(metaParts, kit.Plural(nAcc, "account", "accounts"))
			}
			if bu := strings.TrimSpace(prov.GetBaseUrl()); bu != "" {
				metaParts = append(metaParts, bu)
			}
			desc := modelsFirstNonEmpty(prov.GetStanding(), prov.GetWhy())
			var rowActs []element.Node
			rowActs = append(rowActs, kit.SecondaryBtn("prov-open-"+pname, "Open", style.ToneAuto, func() { setSelected("prov:" + pname) }))
			if svcs != nil && svcs.Providers != nil {
				rowActs = append(rowActs, kit.SecondaryBtn("prov-cfg-"+pname, "Settings", style.ToneAuto, func() { setProvDlg(pname) }))
				rowActs = append(rowActs, component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "prov-en-" + pname, Tooltip: "Enable or disable " + title},
						Value: state.Bind(!prov.GetDisabled(), func(enabled bool) {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								if _, err := svcs.Providers.SetEnabled(bg, &providerv1.SetEnabledRequest{Provider: pname, On: enabled}); err != nil {
									notice(rt.DescribeError(err).Message)
									return
								}
								p.Runtime.RefreshProviders()
								reloadProviders()
							}()
						}),
					},
				}))
			}
			rows = append(rows, kit.DotListRow(t, dot, title, strings.Join(metaParts, " · "), desc, rowActs...))
		}
		if card := kit.GroupCard(t, "", "", nil, rows...); card != nil {
			rightNodes = append(rightNodes, card)
		}
	}

	// Uniform 2-level Tree rail separating Models (routing), Providers (instances + templates), Coding agents, and Local:
	//   ⌄ Models        -> Routing
	//   ⌄ Providers     -> Configured, Add provider, <configured model providers...>
	//   ⌄ Coding agents -> Codex app, ACP agents, <configured ACP agents...>
	//   ⌄ Local         -> Runtime, Catalog
	provChildren := make([]modelsTreeNode, 0, len(modelProvs)+2)
	provChildren = append(provChildren,
		modelsTreeNode{Key: "providers", Label: "Configured"},
		modelsTreeNode{Key: "templates", Label: "Add provider"},
	)
	for _, pr := range modelProvs {
		pname := pr.GetName()
		lbl := modelsFirstNonEmpty(pr.GetDisplayName(), pname)
		if trimmed := strings.TrimSpace(strings.TrimSuffix(lbl, " ("+pname+")")); trimmed != "" {
			lbl = trimmed
		}
		provChildren = append(provChildren, modelsTreeNode{Key: "prov:" + pname, Label: lbl})
	}

	agentChildren := make([]modelsTreeNode, 0, len(acpProvs)+2)
	agentChildren = append(agentChildren,
		modelsTreeNode{Key: "codex", Label: "Codex app"},
		modelsTreeNode{Key: "acp", Label: "ACP agents"},
	)
	for _, pr := range acpProvs {
		pname := pr.GetName()
		lbl := modelsFirstNonEmpty(pr.GetDisplayName(), pname)
		if trimmed := strings.TrimSpace(strings.TrimSuffix(lbl, " ("+pname+")")); trimmed != "" {
			lbl = trimmed
		}
		agentChildren = append(agentChildren, modelsTreeNode{Key: "prov:" + pname, Label: lbl})
	}

	treeRoots := []modelsTreeNode{
		{Key: "routing", Label: "Routing"},
		{
			Key:      "grp:providers",
			Label:    "Providers",
			IsFolder: true,
			Children: provChildren,
		},
		{
			Key:      "grp:agents",
			Label:    "Coding agents",
			IsFolder: true,
			Children: agentChildren,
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
		{Key: "media", Label: "Media generation"},
		{Key: "relay", Label: "API relay"},
	}

	longest := text.Width("Coding agents")
	for _, pr := range cfgProvs {
		lbl := modelsFirstNonEmpty(pr.GetDisplayName(), pr.GetName())
		if w := text.Width(lbl); w > longest {
			longest = w
		}
	}
	leftCols := longest + 12
	minLeft := 22
	maxLeft := 28
	if p.Viewport.W >= 130 {
		minLeft = 30
		maxLeft = 32
	}
	if leftCols < minLeft {
		leftCols = minLeft
	}
	if leftCols > maxLeft {
		leftCols = maxLeft
	}

	var compactTop, leftPane element.Node
	if p.Viewport.W < kit.WideFrom {
		choices := []component.Choice[string]{
			{Item: component.Item{Label: "Models · Routing"}, Value: "routing"},
			{Item: component.Item{Label: "Providers · Configured"}, Value: "providers"},
			{Item: component.Item{Label: "Providers · Add provider"}, Value: "templates"},
		}
		for _, pr := range modelProvs {
			lbl := modelsFirstNonEmpty(pr.GetDisplayName(), pr.GetName())
			choices = append(choices, component.Choice[string]{
				Item:  component.Item{Label: "Providers · " + lbl},
				Value: "prov:" + pr.GetName(),
			})
		}
		choices = append(choices,
			component.Choice[string]{Item: component.Item{Label: "Coding agents · Codex app"}, Value: "codex"},
			component.Choice[string]{Item: component.Item{Label: "Coding agents · ACP agents"}, Value: "acp"},
		)
		for _, pr := range acpProvs {
			lbl := modelsFirstNonEmpty(pr.GetDisplayName(), pr.GetName())
			choices = append(choices, component.Choice[string]{
				Item:  component.Item{Label: "Coding agents · " + lbl},
				Value: "prov:" + pr.GetName(),
			})
		}
		choices = append(choices,
			component.Choice[string]{Item: component.Item{Label: "Local · Runtime"}, Value: "llamacpp"},
			component.Choice[string]{Item: component.Item{Label: "Local · Catalog"}, Value: "catalog"},
			component.Choice[string]{Item: component.Item{Label: "Media generation"}, Value: "media"},
			component.Choice[string]{Item: component.Item{Label: "API relay"}, Value: "relay"},
		)
		compactTop = component.Box(component.Props{Width: style.Full, Padding: style.Edges{Right: 1}, FlexShrink: style.Off},
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "models-split-compact-sec", Width: style.Full},
					Value: state.Bind(selected, setSelected),
				},
				Choices: component.Choices[string]{Options: choices},
			}),
		)
	} else {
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
		leftPane = component.Col(component.Props{
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
			Padding:   style.Edges{Top: 1},
		}, leftChildren...)
	}

	// Zero-remount ResponsiveWorkbench + keyed scroll body so crossing 104 cols preserves panels & dialogs,
	// while switching sections resets scroll cleanly. Media & API relay embed seamlessly inside Models.
	var rightBody element.Node
	if selected == "media" || selected == "relay" {
		rightBody = IntegrationsView(IntegrationsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: selected,
			Argument:   p.Argument,
			Target:     p.Target,
			NavSeq:     p.NavSeq,
			RefreshRev: p.RefreshRev,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	} else {
		rightBody = kit.KeyedScrollBody("models-scroll-"+selected, false, rightNodes...)
	}
	workbench := kit.ResponsiveWorkbench("models-split", p.Viewport, leftCols, compactTop, leftPane, rightBody)

	var overlays []element.Node

	// 1. Direct credential / address Dialog (YAML-encoded fields + API key / Env var / Key command switcher)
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
		case "cmd":
			dlgTitle = "Use key command · " + tgt.DisplayName
			fieldLabel = "Command that prints the API key"
			placeholder = "e.g. op read op://Private/Provider/credential"
			fieldKey = "key_cmd"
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
					notice("Added " + tgt.DisplayName)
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
			encodedVal, err := icebath.EncodeValue(val)
			if err != nil {
				setCredErr(err.Error())
				return
			}
			isSecretMode := tgt.Mode == "key" || tgt.Mode == "token"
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
					Fields:   map[string]string{fieldKey: encodedVal},
				})
				setCredBusy(false)
				if isSecretMode {
					setCredSecret("")
				}
				if err != nil {
					setCredErr(rt.DescribeError(err).Message)
					return
				}
				setCredSecret("")
				setConnectDlg(nil)
				p.Runtime.RefreshProviders()
				notice("Connected " + tgt.DisplayName)
				reloadProviders()
			}()
		}

		var connectSubHeader element.Node
		var dlgBody []element.Node
		if !isAddrOnly && tgt.Mode != "token" {
			connectSubHeader = kit.SegmentedBar("connect-mode", []kit.SegmentOption{
				{Label: "API key", Value: "key"},
				{Label: "Env var", Value: "env"},
				{Label: "Command", Value: "cmd"},
			}, tgt.Mode, func(nextMode string) {
				if credBusy || nextMode == tgt.Mode {
					return
				}
				cp := tgt
				cp.Mode = nextMode
				setCredErr("")
				if nextMode == "env" && tgt.DefaultEnv != "" {
					setCredSecret(tgt.DefaultEnv)
				} else {
					setCredSecret("")
				}
				setConnectDlg(&cp)
			})
		}
		if !isAddrOnly {
			var secretCtl element.Node
			onSecretChange := func(v string) {
				setCredErr("")
				setCredSecret(v)
			}
			if tgt.Mode == "cmd" {
				secretCtl = kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:            "connect-secret-input",
					Value:         state.Bind(credSecret, onSecretChange),
					Placeholder:   placeholder,
					MinRows:       1,
					MaxRows:       4,
					SubmitOnEnter: true,
					AutoFocus:     true,
					Disabled:      credBusy,
					InModal:       true,
					OnSubmit:      func(string) { submitConnect() },
				})
			} else {
				secretCtl = component.Input(component.InputProps{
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
							Value: state.Bind(credSecret, onSecretChange),
						},
						Placeholder: placeholder,
						OnSubmit:    func(string) { submitConnect() },
					},
					Mask: mask,
				})
			}
			dlgBody = append(dlgBody, component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text(fieldLabel, style.Style{FG: t.FGSecondary}),
				secretCtl,
			))
			if tgt.SignupURL != "" && tgt.Mode == "key" {
				dlgBody = append(dlgBody, component.Text("Get an API key at "+tgt.SignupURL, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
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
							Value: state.Bind(credURL, func(v string) {
								setCredErr("")
								setCredURL(v)
							}),
						},
						Placeholder: "https://api.example.com/v1",
						OnSubmit:    func(string) { submitConnect() },
					},
				}),
			))
		}
		titleFieldLabel := "Account label (optional)"
		titlePlaceholder := "Work or Personal"
		if isAddrOnly {
			titleFieldLabel = "Display name (optional)"
			titlePlaceholder = "Local server"
		}
		dlgBody = append(dlgBody, component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text(titleFieldLabel, style.Style{FG: t.FGSecondary}),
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
					Placeholder: titlePlaceholder,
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
		dlgActions = append(dlgActions, kit.SecondaryBtn("connect-cancel", "Cancel", style.ToneAuto, closeConnect))
		if !credBusy {
			dlgActions = append(dlgActions, kit.PrimaryBtn("connect-save", saveLbl, style.Primary, submitConnect))
		}

		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:        "models-connect-dialog",
			Title:     dlgTitle,
			SubHeader: connectSubHeader,
			MaxWidth:  64,
			OnClose:   closeConnect,
			Actions:   dlgActions,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, dlgBody...)))
	}

	// 1b. Outside sign-in instructions modal (Method.Outside == true)
	if outsideDlg != nil {
		info := outsideDlg
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "models-outside-auth-dialog",
			Title:    info.Title,
			MaxWidth: 64,
			OnClose:  func() { setOutsideDlg(nil) },
			Actions: []element.Node{
				kit.PrimaryBtn("models-outside-auth-ok", "Close", style.Primary, func() { setOutsideDlg(nil) }),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1},
			component.Text(info.Body, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
		)))
	}

	// 1c. Sign-in Proxy settings & diagnostics modal (P0-4)
	if proxyDlgOpen {
		px := data.ProxyStatus
		var body []element.Node
		if px == nil {
			body = append(body, kit.LoadingRow(t, "Loading sign-in proxy status..."))
		} else {
			stLabel := "Off"
			if px.GetEnabled() && px.GetListening() {
				stLabel = "Listening at " + modelsFirstNonEmpty(px.GetBaseUrl(), px.GetAddress())
			} else if px.GetEnabled() {
				stLabel = "Enabled · not listening"
			}
			body = append(body, kit.SettingRow(t, "Sign-in proxy", stLabel, "Forwards local OpenAI-compatible requests using this profile's provider sign-in.",
				component.Switch(component.ToggleProps{Field: component.Field[bool]{
					Props: component.Props{ID: "proxy-dlg-enabled", Disabled: proxyBusy},
					Value: state.Bind(px.GetEnabled(), func(next bool) {
						toggleSignInProxy(next, "")
					}),
				}}), false))

			if prob := strings.TrimSpace(px.GetProblem()); prob != "" {
				body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
					component.Text(prob, style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				))
			}

			// Upstream selector ("auto" + offers)
			curUp := "auto"
			if u := px.GetUpstream(); u != nil && u.GetName() != "" {
				curUp = u.GetName()
			}
			upChoices := []component.Choice[string]{
				{Item: component.Item{Label: "Automatic (first ready sign-in)"}, Value: "auto"},
			}
			for _, off := range px.GetOffers() {
				up := off.GetUpstream()
				if up == nil || up.GetName() == "" {
					continue
				}
				lbl := modelsFirstNonEmpty(off.GetLabel(), up.GetTitle(), up.GetName())
				if off.GetReady() {
					lbl += " · ready"
				} else {
					lbl += " · not signed in"
				}
				upChoices = append(upChoices, component.Choice[string]{Item: component.Item{Label: lbl}, Value: up.GetName()})
			}
			body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Upstream", "", "Provider sign-in attached to forwarded requests.",
				kit.MarkTall(component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "proxy-dlg-upstream", Width: style.Cells(32), Disabled: proxyBusy},
						Value: state.Bind(curUp, func(next string) {
							saveProxySettings([]icebath.SettingValue{{Key: "signin_proxy.upstream", Value: next}}, false, "Updated sign-in proxy upstream.")
						}),
					},
					Choices: component.Choices[string]{Options: upChoices},
				})), false))

			// Address editor (signin_proxy.address) with non-loopback exposure consent confirmation
			saveAddr := func() {
				addr := strings.TrimSpace(proxyAddrInput)
				if addr == "" {
					setProxyErr("Proxy address cannot be empty.")
					return
				}
				setProxyErr("")
				if !modelsIsLoopbackAddr(addr) {
					setConfirmDlg(&confirmModelAction{
						ID:      "signin-proxy-expose-confirm",
						Title:   "Expose sign-in proxy on the network?",
						Message: fmt.Sprintf("Listening on %s allows programs on other computers to reach your model accounts using the generated access key.", addr),
						Label:   "Save address",
						Tone:    style.Danger,
						Run: func() {
							saveProxySettings([]icebath.SettingValue{{Key: "signin_proxy.address", Value: addr}}, true, "Updated sign-in proxy address.")
						},
					})
					return
				}
				saveProxySettings([]icebath.SettingValue{{Key: "signin_proxy.address", Value: addr}}, false, "Updated sign-in proxy address.")
			}
			body = append(body, kit.Hairline(t, 1), component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Listen address", style.Style{FG: t.FGSecondary}),
				component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "proxy-dlg-address", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, Disabled: proxyBusy},
								Value: state.Bind(proxyAddrInput, func(v string) {
									setProxyErr("")
									setProxyAddrInput(v)
								}),
							},
							Placeholder: "127.0.0.1:8653",
							OnSubmit:    func(string) { saveAddr() },
						},
					}),
					kit.SecondaryBtn("proxy-dlg-addr-save", "Save", style.ToneAuto, saveAddr),
				),
			))
			if proxyErr != "" {
				body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text(proxyErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			}

			// Access key reveal (SignInProxyService.Status{Reveal: true})
			if px.GetKeyed() || px.GetKeyVariable() != "" {
				keyDesc := "Required for non-loopback connections."
				if kv := strings.TrimSpace(px.GetKeyVariable()); kv != "" {
					keyDesc = "Stored in " + kv + "."
				}
				if data.ProxyKey != "" {
					body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "Access key", px.GetKeyVariable(), data.ProxyKey,
						kit.SecondaryBtn("proxy-dlg-hide-key", "Hide", style.ToneAuto, func() {
							updateData(func(d *modelsData) { d.ProxyKey = "" })
						}),
					))
				} else {
					body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "Access key", px.GetKeyVariable(), keyDesc,
						kit.SecondaryBtn("proxy-dlg-reveal-key", "Reveal key", style.ToneAuto, func() {
							if svcs == nil || svcs.SignInProxy == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								resp, err := svcs.SignInProxy.Status(bg, &proxyv1.StatusRequest{Reveal: true})
								if err != nil {
									notice(rt.DescribeError(err).Message)
									return
								}
								if k := strings.TrimSpace(resp.GetKey()); k != "" {
									updateData(func(d *modelsData) { d.ProxyKey = k })
								} else {
									notice("No access key is configured yet.")
								}
							}()
						}),
					))
				}
			}

			// Available upstreams with Offer.Expires and Upstream.Paths
			if len(px.GetOffers()) > 0 {
				var offerRows []element.Node
				for _, off := range px.GetOffers() {
					up := off.GetUpstream()
					if up == nil {
						continue
					}
					oDot := t.FGDisabled
					oMeta := "not signed in"
					if off.GetReady() {
						oDot = t.Success
						oMeta = "ready"
					}
					if off.GetExpires() != nil {
						oMeta += " · expires " + off.GetExpires().AsTime().Local().Format("Jan 2 15:04")
					}
					var oDescParts []string
					if !off.GetReady() && strings.TrimSpace(off.GetRemedy()) != "" {
						oDescParts = append(oDescParts, off.GetRemedy())
					} else if strings.TrimSpace(up.GetAbout()) != "" {
						oDescParts = append(oDescParts, up.GetAbout())
					}
					if len(up.GetPaths()) > 0 {
						oDescParts = append(oDescParts, "Paths: "+strings.Join(up.GetPaths(), ", "))
					}
					offerRows = append(offerRows, kit.DotListRow(t, oDot, modelsFirstNonEmpty(off.GetLabel(), up.GetTitle(), up.GetName()), oMeta, strings.Join(oDescParts, " · ")))
				}
				body = append(body, kit.GroupCard(t, "Upstreams", "", nil, offerRows...))
			}

			if n := strings.TrimSpace(px.GetNotice()); n != "" {
				body = append(body, component.Text(n, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "models-proxy-dialog",
			Title:    "Sign-in proxy",
			MaxWidth: 74,
			OnClose:  closeProxyDialog,
			Actions:  []element.Node{kit.SecondaryBtn("proxy-dlg-close", "Close", style.ToneAuto, closeProxyDialog)},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...)))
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
						_, err := svcs.Providers.Allow(bg, &providerv1.AllowRequest{Provider: gp.Provider, Model: gp.Model})
						cancel()
						if err != nil {
							notice(rt.DescribeError(err).Message)
							return
						}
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

	// 3. Provider and account settings (mounted with explicit Key for clean state isolation)
	for _, pr := range cfgProvs {
		prov := pr
		if prov.GetName() == provDlg && provDlg != "" {
			overlays = append(overlays, ProviderDialog(ProviderDialogProps{
				Runtime:   p.Runtime,
				Provider:  prov,
				OnChanged: providerChanged,
				OnConfirm: setConfirmDlg,
				OnClose:   func() { setProvDlg("") },
				OnNotice:  p.OnNotice,
			}))
		}
		if prov.GetName() != accDlg[0] {
			continue
		}
		for _, acc := range prov.GetAccounts() {
			if acc.GetName() != accDlg[1] {
				continue
			}
			overlays = append(overlays, AccountDialog(AccountDialogProps{
				Runtime:  p.Runtime,
				Provider: prov,
				Account:  acc,
				OnRenamed: func(to string) {
					setAccDlg([2]string{prov.GetName(), to})
				},
				OnChanged: func() { providerChanged(prov.GetName(), nil) },
				OnConfirm: setConfirmDlg,
				OnSignIn:  p.OnSignIn,
				OnClose:   func() { setAccDlg([2]string{}) },
				OnNotice:  p.OnNotice,
			}))
			break
		}
	}

	// 4. Confirmation dialog (destructive actions & sign-in proxy consent)
	if confirmDlg != nil {
		cd := confirmDlg
		tone := cd.Tone
		if tone == style.ToneAuto {
			tone = style.Danger
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           cd.ID,
			Title:        cd.Title,
			Message:      cd.Message,
			ConfirmLabel: cd.Label,
			CancelLabel:  "Cancel",
			ConfirmTone:  tone,
			OnCancel:     func() { setConfirmDlg(nil) },
			OnConfirm: func() {
				setConfirmDlg(nil)
				if cd.Run != nil {
					cd.Run()
				}
			},
		}))
	}

	// Always return a consistent root Col wrapper so opening/closing overlays never remounts workbench.
	return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero}, append([]element.Node{workbench}, overlays...)...)
})

func modelsFirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func renderLocalRuntime(
	t style.Theme,
	p ModelsViewProps,
	data modelsData,
	setConfirmDlg func(*confirmModelAction),
	reload func(),
) []element.Node {
	svcs := p.Runtime.Services()
	var headActs []element.Node
	if p.OnNavigate != nil {
		headActs = append(headActs, kit.SecondaryBtn("local-settings", "Settings", style.ToneAuto, func() {
			p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: "llamacpp"})
		}))
	}
	nodes := []element.Node{
		kit.SectionHead(t, "Local runtime", "Run local models on this machine", headActs...),
	}

	controlServer := func(verb string) {
		if svcs == nil || svcs.Runner == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.Runner.Control(bg, &runnerv1.ControlRequest{
				Name: modelsLocalService,
				Unit: modelsLocalUnit,
				Verb: verb,
			})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if p.OnNotice != nil {
				if ref := strings.TrimSpace(resp.GetRefusal()); ref != "" {
					msg := ref
					if hint := strings.TrimSpace(resp.GetHint()); hint != "" {
						msg += " " + hint
					}
					p.OnNotice(msg)
				} else if done := strings.TrimSpace(resp.GetDone()); done != "" {
					p.OnNotice(done)
				}
			}
		}()
	}

	// 1. Hardware & Engine status
	if data.Local != nil {
		hwLabelRow := func(title, meta string) element.Node {
			return component.Row(component.Props{
				Width:          style.Full,
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Start,
				Gap:            2,
				FlexShrink:     style.Off,
				When: style.When{
					style.MaxWidth(76): {FlexDirection: style.Column, AlignItems: style.Start, Gap: 0},
				},
			},
				component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapWord, FlexShrink: style.Off}),
				component.Text(meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord, FlexShrink: style.On}),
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
			gpuMeta := fmt.Sprintf("%s · %s / %s VRAM", g.GetVendor(), kit.FormatBytes(used), kit.FormatBytes(g.GetMemory()))
			if g.GetCuda() != "" {
				gpuMeta += " · CUDA " + g.GetCuda()
			}
			if g.GetBusy() >= 0 {
				gpuMeta += fmt.Sprintf(" · %d%% busy", g.GetBusy())
			}
			hwRows = append(hwRows, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				hwLabelRow(g.GetName(), gpuMeta),
				component.Progress(component.ProgressProps{Props: component.Props{Width: style.Full}, Value: ratio, ShowPercent: true}),
			))
		}
		if data.Local.GetMemoryTotal() > 0 {
			usedRam := data.Local.GetMemoryTotal() - data.Local.GetMemoryAvailable()
			if usedRam < 0 {
				usedRam = 0
			}
			ratio := float64(usedRam) / float64(data.Local.GetMemoryTotal())
			ramMeta := fmt.Sprintf("%s / %s", kit.FormatBytes(usedRam), kit.FormatBytes(data.Local.GetMemoryTotal()))
			if data.Local.GetUnified() {
				ramMeta += " (unified)"
			}
			hwRows = append(hwRows, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				hwLabelRow("System memory", ramMeta),
				component.Progress(component.ProgressProps{Props: component.Props{Width: style.Full}, Value: ratio, ShowPercent: true}),
			))
		}

		// Hardware summary key-value rows (Budget, Battery, Models folder, CPU)
		var sysKV []element.Node
		addKV := func(lbl, val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			sysKV = append(sysKV, component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Text(lbl, style.Style{FG: t.FGSecondary, Width: style.Cells(16), TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Text(val, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			))
		}
		var budgets []string
		if data.Local.GetBudgetGpu() > 0 {
			budgets = append(budgets, "GPU "+kit.FormatBytes(data.Local.GetBudgetGpu()))
		}
		if data.Local.GetBudgetRam() > 0 && !data.Local.GetUnified() {
			budgets = append(budgets, "RAM "+kit.FormatBytes(data.Local.GetBudgetRam()))
		}
		if len(budgets) > 0 {
			addKV("Memory budget", strings.Join(budgets, " · "))
		}
		if bat := data.Local.GetBattery(); bat != nil && bat.GetPresent() {
			bState := fmt.Sprintf("%d%%", bat.GetPercent())
			if bat.GetDraining() {
				bState += " (on battery)"
			}
			addKV("Battery", bState)
		}
		if folder := strings.TrimSpace(data.Local.GetFolder()); folder != "" {
			fStr := folder
			if data.Local.GetFolderSize() > 0 {
				fStr += " (" + kit.FormatBytes(data.Local.GetFolderSize()) + ")"
			}
			addKV("Models folder", fStr)
		}
		if len(sysKV) > 0 {
			hwRows = append(hwRows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, sysKV...))
		}

		// Engine runtime + server control (Start / Stop / Restart)
		engineDot := t.Warning
		var engineActs []element.Node
		srv := data.Local.GetServer()
		if strings.TrimSpace(data.Local.GetEngine()) != "" {
			engineDot = t.Success
			if svcs != nil && svcs.Runner != nil {
				if srv != nil && srv.GetRunning() {
					engineActs = append(engineActs,
						kit.SecondaryBtn("local-srv-restart", "Restart", style.ToneAuto, func() { controlServer("restart") }),
						kit.SecondaryBtn("local-srv-stop", "Stop", style.Danger, func() { controlServer("down") }),
					)
				} else {
					engineActs = append(engineActs, kit.PrimaryBtn("local-srv-start", "Start server", style.Primary, func() { controlServer("up") }))
				}
			}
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
			engStr := eng
			if ver := strings.TrimSpace(data.Local.GetEngineVersion()); ver != "" {
				engStr += " " + ver
			}
			diskMeta = append(diskMeta, engStr)
		}
		if ch := strings.TrimSpace(data.Local.GetChoice()); ch != "" && ch != "auto" {
			diskMeta = append(diskMeta, "backend: "+ch)
		}
		if data.Local.GetFree() > 0 {
			diskMeta = append(diskMeta, kit.FormatBytes(data.Local.GetFree())+" free")
		}
		if srv != nil && srv.GetRunning() {
			diskMeta = append(diskMeta, fmt.Sprintf("port %d", srv.GetPort()))
			if srv.GetPid() > 0 {
				diskMeta = append(diskMeta, fmt.Sprintf("PID %d", srv.GetPid()))
			}
			if srv.GetMost() > 0 {
				diskMeta = append(diskMeta, fmt.Sprintf("%d/%d loaded", len(data.Local.GetLoaded()), srv.GetMost()))
			}
		} else if data.Local.GetEnabled() {
			diskMeta = append(diskMeta, "auto-start on")
		} else {
			diskMeta = append(diskMeta, "manual start")
		}

		var srvDescParts []string
		if un := strings.TrimSpace(data.Local.GetUnready()); un != "" {
			srvDescParts = append(srvDescParts, un)
		}
		if srv != nil && srv.GetRunning() {
			if srv.GetBackend() != "" || srv.GetVersion() != "" {
				srvDescParts = append(srvDescParts, strings.TrimSpace(srv.GetBackend()+" "+srv.GetVersion()))
			}
			if srv.GetSinceUnix() > 0 {
				srvDescParts = append(srvDescParts, "up "+kit.FormatDurationShort(time.Since(time.Unix(srv.GetSinceUnix(), 0))))
			}
			if srv.GetAddress() != "" {
				srvDescParts = append(srvDescParts, srv.GetAddress())
			}
			if srv.GetRestarts() > 0 {
				srvDescParts = append(srvDescParts, fmt.Sprintf("%d restarts (24h)", srv.GetRestarts()))
			}
			if srv.GetLog() != "" {
				srvDescParts = append(srvDescParts, "log: "+srv.GetLog())
			}
		}
		hwRows = append(hwRows, kit.DotListRow(t, engineDot, "llama.cpp runtime", strings.Join(diskMeta, " · "), strings.Join(srvDescParts, " · "), engineActs...))

		// Engine ladder (failed rungs with Retry + installed/available rungs summary)
		var availRungs []string
		for _, rung := range data.Local.GetLadder() {
			if rung.GetFailed() != "" && svcs != nil && svcs.LocalModels != nil {
				backend := rung.GetBackend()
				hwRows = append(hwRows, kit.DotListRow(t, t.Danger, rung.GetTitle(), "failed to start", rung.GetFailed(),
					kit.SecondaryBtn("local-retry-"+backend, "Retry", style.ToneAuto, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							resp, err := svcs.LocalModels.Retry(bg, &llamacppv1.RetryRequest{Backend: backend})
							if p.OnNotice == nil {
								return
							}
							if err != nil {
								p.OnNotice(rt.DescribeError(err).Message)
								return
							}
							p.OnNotice(resp.GetSaid())
						}()
					})))
				continue
			}
			if !rung.GetOut() {
				rLabel := modelsFirstNonEmpty(rung.GetTitle(), rung.GetBackend())
				if rung.GetInstalled() != "" {
					rLabel += " (" + rung.GetInstalled() + ")"
				}
				availRungs = append(availRungs, rLabel)
			}
		}
		if len(availRungs) > 0 {
			hwRows = append(hwRows, component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Text("Backends", style.Style{FG: t.FGSecondary, Width: style.Cells(16), TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Text(strings.Join(availRungs, ", "), style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			))
		}

		if card := kit.GroupCard(t, "Hardware and runtime", "", nil, hwRows...); card != nil {
			nodes = append(nodes, card)
		}
	} else if data.LocalLoading {
		nodes = append(nodes, kit.LoadingRow(t, "Inspecting hardware and local runtime..."))
	}

	// 2. Loaded models in VRAM / RAM (OverviewResponse.Loaded)
	if data.Local != nil && len(data.Local.GetLoaded()) > 0 {
		llamaProv := modelsLlamaProvider(data)
		var loadedRows []element.Node
		for _, ld := range data.Local.GetLoaded() {
			l := ld
			lDot := t.Success
			if strings.EqualFold(l.GetStatus(), "loading") {
				lDot = t.Primary
			} else if l.GetSpilled() {
				lDot = t.Warning
			}
			var lMeta []string
			if l.GetStatus() != "" {
				lMeta = append(lMeta, l.GetStatus())
			}
			if l.GetMemory() > 0 {
				lMeta = append(lMeta, kit.FormatBytes(l.GetMemory()))
			}
			if l.GetOf() > 0 {
				lMeta = append(lMeta, fmt.Sprintf("%d/%d GPU layers", l.GetLayers(), l.GetOf()))
			}
			if l.GetSpilled() {
				lMeta = append(lMeta, "spills to RAM")
			}
			win := l.GetGranted()
			if win == 0 {
				win = l.GetWindow()
			}
			if win > 0 {
				lMeta = append(lMeta, fmt.Sprintf("%dK ctx", win/1000))
			}
			var lDesc []string
			if l.GetStage() != "" {
				lDesc = append(lDesc, l.GetStage())
			}
			if l.GetReason() != "" {
				lDesc = append(lDesc, l.GetReason())
			}
			if l.GetUsedUnix() > 0 {
				lDesc = append(lDesc, "last used "+time.Unix(l.GetUsedUnix(), 0).Local().Format("15:04"))
			}
			var lActs []element.Node
			if llamaProv != "" && svcs != nil && svcs.Providers != nil {
				mid := l.GetId()
				lActs = append(lActs, kit.SecondaryBtn("local-loaded-unload-"+mid, "Unload", style.ToneAuto, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
						defer cancel()
						resp, err := svcs.Providers.Unload(bg, &providerv1.UnloadRequest{Provider: llamaProv, Model: mid})
						if p.OnNotice != nil {
							if err != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if s := strings.TrimSpace(resp.GetSaid()); s != "" {
								p.OnNotice(s)
							}
						}
					}()
				}))
			}
			loadedRows = append(loadedRows, kit.DotListRow(t, lDot, l.GetId(), strings.Join(lMeta, " · "), strings.Join(lDesc, " · "), lActs...))
			if strings.EqualFold(l.GetStatus(), "loading") && l.GetPercent() >= 0 {
				loadedRows = append(loadedRows, component.Progress(component.ProgressProps{
					Props:       component.Props{Width: style.Full, Label: l.GetStage()},
					Value:       min(float64(l.GetPercent()), 100) / 100,
					ShowPercent: true,
				}))
			}
		}
		if card := kit.GroupCard(t, "Loaded in memory", kit.Plural(len(data.Local.GetLoaded()), "model", "models"), nil, loadedRows...); card != nil {
			nodes = append(nodes, card)
		}
	}

	// 3. Active download / engine install jobs
	if jobs := engines.JobsPanel(engines.JobsPanelProps{
		Runtime:       p.Runtime,
		FilterOwner:   modelsLocalService,
		HideWhenEmpty: true,
		Title:         "Downloads and setup",
		OnNotice:      p.OnNotice,
	}); jobs != nil {
		nodes = append(nodes, jobs)
	}

	// 4. Downloaded local models
	if data.Local != nil && len(data.Local.GetModels()) > 0 {
		primaryLocal := data.Local.GetPrimary()
		var dlRows []element.Node
		missingLoaderHint := false
		for _, m := range data.Local.GetModels() {
			mdl := m
			title := mdl.GetName()
			if title == "" {
				title = mdl.GetId()
			}
			var metaParts []string
			if mdl.GetArchitecture() != "" {
				metaParts = append(metaParts, mdl.GetArchitecture())
			}
			if mdl.GetQuant() != "" {
				metaParts = append(metaParts, mdl.GetQuant())
			}
			if mdl.GetSize() > 0 {
				metaParts = append(metaParts, kit.FormatBytes(mdl.GetSize()))
			}
			if mdl.GetReach() > 0 {
				metaParts = append(metaParts, fmt.Sprintf("up to %dK ctx", mdl.GetReach()/1000))
			} else if mdl.GetTrained() > 0 {
				metaParts = append(metaParts, "does not fit")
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
			opts, hasLoader := localModelOptions(p, data, mdl, reload)
			if !hasLoader {
				missingLoaderHint = true
			}
			isPrim := primaryLocal != "" && primaryLocal == mdl.GetId()
			dlDot := style.NoColor
			if mdl.GetProblem() != "" || (mdl.GetReach() == 0 && mdl.GetTrained() > 0) {
				dlDot = t.Warning
			}
			if isPrim {
				dlDot = t.Success
				if len(opts) > 0 {
					acts = append(acts, kit.SplitButton(kit.SplitButtonProps{
						ID:        "local-more-" + mdl.GetId(),
						Label:     opts[0].Label,
						OnDefault: opts[0].Run,
						Options:   opts,
					}))
				}
			} else if svcs != nil && svcs.LocalModels != nil {
				mid := mdl.GetId()
				useModel := func() {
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
				}
				acts = append(acts, kit.SplitButton(kit.SplitButtonProps{
					ID:        "local-use-" + mid,
					Label:     "Use",
					Primary:   true,
					Tone:      style.Primary,
					OnDefault: useModel,
					Options:   opts,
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
			var descParts []string
			if mdl.GetProblem() != "" {
				descParts = append(descParts, mdl.GetProblem())
			}
			if mdl.GetEntry() != "" {
				descParts = append(descParts, mdl.GetEntry())
			} else if mdl.GetPath() != "" {
				descParts = append(descParts, mdl.GetPath())
			}
			dlRows = append(dlRows, kit.DotListRow(t, dlDot, title, strings.Join(metaParts, " · "), strings.Join(descParts, " · "), acts...))
		}
		if missingLoaderHint {
			dlRows = append(dlRows, component.Text("Use a local model once to add the llama.cpp provider and enable direct Load/Unload controls.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if card := kit.GroupCard(t, "Downloaded models", fmt.Sprintf("%d on disk", len(data.Local.GetModels())), nil, dlRows...); card != nil {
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
	openRepo string,
	openRepoSeq uint64,
	onOpenBuilds func(repo string),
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
		kit.SectionHead(t, "Model catalog", "Hardware-fit local models", catHeadActs...),
		HubSearchPanel(HubSearchPanelProps{
			Runtime:     p.Runtime,
			Filter:      localFilter,
			OnFilter:    setLocalFilter,
			OpenRepo:    openRepo,
			OpenRepoSeq: openRepoSeq,
			OnNotice:    p.OnNotice,
		}),
	}

	// Render live download/setup jobs right on Catalog too so clicking Download/Use shows immediate progress.
	if jobs := engines.JobsPanel(engines.JobsPanelProps{
		Runtime:       p.Runtime,
		FilterOwner:   modelsLocalService,
		HideWhenEmpty: true,
		Title:         "Downloads and setup",
		OnNotice:      p.OnNotice,
	}); jobs != nil {
		nodes = append(nodes, jobs)
	}

	if len(data.Catalog) == 0 {
		if data.CatalogLoading {
			nodes = append(nodes, kit.LoadingRow(t, "Fetching hardware-fit model catalog..."))
			return nodes
		}
		nodes = append(nodes, kit.EmptyState(t, "No catalog entries loaded", "Refresh the catalog to browse GGUF models that fit this machine",
			kit.PrimaryBtn("local-scan", "Refresh catalog", style.Primary, refreshCatalog),
		))
		return nodes
	}

	freeDisk := data.Local.GetFree()
	q := strings.ToLower(strings.TrimSpace(localFilter))
	var catRows []element.Node
	for _, fit := range data.Catalog {
		f := fit
		if q != "" && !strings.Contains(strings.ToLower(f.GetName()+" "+f.GetRepo()+" "+f.GetQuant()+" "+f.GetDescription()+" "+f.GetWhy()), q) {
			continue
		}
		dot := t.Success
		var metaParts []string
		if f.GetRecommended() {
			metaParts = append(metaParts, "recommended")
		}
		metaParts = append(metaParts, fmt.Sprintf("%s · %s", f.GetQuant(), kit.FormatBytes(f.GetSize())))
		if f.GetWindow() > 0 {
			metaParts = append(metaParts, fmt.Sprintf("%dK ctx", f.GetWindow()/1000))
		}
		if f.GetSees() {
			metaParts = append(metaParts, "vision")
		}
		if !f.GetFits() {
			dot = t.Danger
		} else if f.GetSpilled() {
			dot = t.Warning
			metaParts = append(metaParts, "spills to RAM")
		}
		if f.GetSpeed() > 0 {
			metaParts = append(metaParts, fmt.Sprintf("%.0f tok/s", f.GetSpeed()))
		}
		lowDisk := freeDisk > 0 && f.GetDownloaded() == "" && f.GetSize() > freeDisk
		if lowDisk {
			dot = t.Warning
			metaParts = append(metaParts, "not enough disk space")
		}

		var right []element.Node
		if svcs != nil && svcs.LocalModels != nil {
			if f.GetRepo() != "" && onOpenBuilds != nil {
				repoID := f.GetRepo()
				right = append(right, kit.SecondaryBtn("local-cat-builds-"+f.GetId(), "Other builds", style.ToneAuto, func() {
					onOpenBuilds(repoID)
				}))
			}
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

		var descParts []string
		if r := strings.TrimSpace(f.GetReason()); r != "" {
			descParts = append(descParts, r)
		}
		if d := strings.TrimSpace(f.GetDescription()); d != "" {
			descParts = append(descParts, d)
		} else if w := strings.TrimSpace(f.GetWhy()); w != "" {
			descParts = append(descParts, w)
		}
		if needs := strings.TrimSpace(f.GetNeeds()); needs != "" {
			descParts = append(descParts, "Requires llama.cpp "+needs+" or newer")
		}
		if lowDisk {
			descParts = append(descParts, fmt.Sprintf("Needs %s (%s free)", kit.FormatBytes(f.GetSize()), kit.FormatBytes(freeDisk)))
		}
		catRows = append(catRows, kit.DotListRow(t, dot, f.GetName(), strings.Join(metaParts, " · "), strings.Join(descParts, " · "), right...))
	}
	if len(catRows) == 0 {
		nodes = append(nodes, kit.EmptyState(t, "No models match \""+localFilter+"\"", "Clear the filter to see all catalog entries.", nil))
	} else if card := kit.GroupCard(t, "Model catalog", kit.Plural(len(catRows), "model", "models"), nil, catRows...); card != nil {
		nodes = append(nodes, card)
	}
	return nodes
}
