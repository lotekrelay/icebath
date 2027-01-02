package tui

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type modelPickerGuard struct {
	Provider  string
	Model     string
	SessionID string
	Resp      *providerv1.GuardResponse
}

type chatModelsState struct {
	Groups       []chat.ProviderGroup
	Loading      bool
	Err          string
	Refresh      func()
	Select       func(provider, model string)
	Overlay      func(t style.Theme) element.Node
	CloseOverlay func() bool
}

// useChatModels manages live provider-grouped models and model switching for the right-side Chat panel.
func useChatModels(
	c *state.Ctx,
	r *rt.Runtime,
	shell rt.ShellSnapshot,
	sess rt.SessionSnapshot,
	open bool,
	onPicked func(),
	onNotice func(string),
) chatModelsState {
	groups, setGroups := state.UseState[[]chat.ProviderGroup](c, nil)
	loading, setLoading := state.UseState(c, false)
	errText, setErrText := state.UseState(c, "")
	guardDlg, setGuardDlg := state.UseState[*modelPickerGuard](c, nil)
	seqRef := state.UseRef(c, &atomic.Uint64{})
	muRef := state.UseRef(c, &sync.Mutex{})
	groupsRef := state.UseRef[[]chat.ProviderGroup](c, nil)
	noticeRef := state.UseRef(c, onNotice)
	noticeRef.Current = onNotice
	pickedRef := state.UseRef(c, onPicked)
	pickedRef.Current = onPicked
	sessRef := state.UseRef(c, sess)
	sessRef.Current = sess

	notify := func(msg string) {
		if noticeRef.Current != nil && strings.TrimSpace(msg) != "" {
			noticeRef.Current(msg)
		}
	}

	commitGroups := func(next []chat.ProviderGroup) {
		cp := make([]chat.ProviderGroup, len(next))
		copy(cp, next)
		groupsRef.Current = cp
		setGroups(cp)
	}

	load := func(forceRefresh bool) {
		svcs := r.Services()
		if svcs == nil || svcs.Providers == nil {
			return
		}
		seq := seqRef.Current.Add(1)
		setLoading(true)
		setErrText("")

		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 20*time.Second)
			defer cancel()

			listResp, err := svcs.Providers.List(bg, &providerv1.ListRequest{})
			if seqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			if err != nil {
				setLoading(false)
				setErrText(rt.DescribeError(err).Message)
				return
			}

			var initial []chat.ProviderGroup
			for _, pr := range listResp.GetProviders() {
				if pr == nil || pr.GetDisabled() || strings.TrimSpace(pr.GetName()) == "" || strings.EqualFold(pr.GetApiMode(), "acp") {
					continue
				}
				initial = append(initial, chat.ProviderGroup{
					Name:         pr.GetName(),
					DisplayName:  pr.GetDisplayName(),
					DefaultModel: strings.TrimSpace(pr.GetDefaultModel()),
					Ready:        pr.GetReady(),
					Local:        pr.GetLocal(),
					Loading:      pr.GetReady(),
					Models:       fallbackModelOptions(pr),
				})
			}
			muRef.Current.Lock()
			commitGroups(initial)
			muRef.Current.Unlock()
			setLoading(false)

			var wg sync.WaitGroup
			for idx, g := range initial {
				if !g.Ready {
					continue
				}
				pr := findProviderByName(listResp.GetProviders(), g.Name)
				i := idx
				pname := g.Name
				wg.Add(1)
				go func() {
					defer wg.Done()
					mCtx, mCancel := context.WithTimeout(bg, 15*time.Second)
					defer mCancel()

					mResp, mErr := svcs.Providers.Models(mCtx, &providerv1.ModelsRequest{
						Provider: pname,
						Cached:   !forceRefresh,
						Refresh:  forceRefresh,
					})
					if !forceRefresh && mErr == nil && len(mResp.GetDetails()) == 0 && len(mResp.GetModels()) == 0 {
						if liveResp, liveErr := svcs.Providers.Models(mCtx, &providerv1.ModelsRequest{Provider: pname}); liveErr == nil && liveResp != nil {
							mResp = liveResp
						}
					}
					if seqRef.Current.Load() != seq || bg.Err() != nil {
						return
					}
					opts := buildModelOptions(mResp, pr)
					note := ""
					if mErr != nil {
						note = rt.DescribeError(mErr).Message
					} else if mResp != nil {
						note = strings.TrimSpace(mResp.GetUnlisted())
					}
					muRef.Current.Lock()
					cur := groupsRef.Current
					if i < len(cur) && cur[i].Name == pname {
						next := make([]chat.ProviderGroup, len(cur))
						copy(next, cur)
						next[i].Loading = false
						next[i].Models = opts
						next[i].Note = note
						commitGroups(next)
					}
					muRef.Current.Unlock()
				}()
			}
			wg.Wait()
		}()
	}

	provChangeRev := shell.Changes["providers"]
	state.UseEffect(c, func() state.Cleanup {
		if !open || !shell.Connected {
			return nil
		}
		load(false)
		return nil
	}, state.On(r, open, shell.Connected, shell.Profile, shell.PrimaryProvider, shell.PrimaryModel, provChangeRev))

	applySelection := func(provName, modelID, sessionID, token string) {
		svcs := r.Services()
		if svcs == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
			defer cancel()

			if sessionID != "" && svcs.Agent != nil {
				resp, err := svcs.Agent.SetModel(bg, &agentv1.SetModelRequest{
					SessionId: sessionID,
					Provider:  provName,
					Model:     modelID,
					Reach:     "session",
					Confirm:   token,
				})
				if err != nil {
					notify(rt.DescribeError(err).Message)
					return
				}
				r.RefreshProviders()
				msg := strings.TrimSpace(resp.GetSaid())
				if msg == "" {
					msg = "Model set to " + modelID
				}
				notify(msg)
				if pickedRef.Current != nil {
					pickedRef.Current()
				}
				return
			}

			if svcs.Providers == nil {
				return
			}
			resp, err := svcs.Providers.SetPrimary(bg, &providerv1.SetPrimaryRequest{
				Provider: provName,
				Model:    modelID,
				Token:    token,
			})
			if err != nil {
				notify(rt.DescribeError(err).Message)
				return
			}
			r.RefreshProviders()
			msg := strings.TrimSpace(resp.GetSaid())
			if msg == "" {
				msg = "Default model set to " + modelID
			}
			notify(msg)
			if pickedRef.Current != nil {
				pickedRef.Current()
			}
		}()
	}

	selectModel := func(provName, modelID string) {
		provName = strings.TrimSpace(provName)
		modelID = strings.TrimSpace(modelID)
		if provName == "" || modelID == "" {
			return
		}
		curSess := sessRef.Current
		if curSess.ReadOnly() {
			return
		}
		sessionID := curSess.SessionID
		svcs := r.Services()
		if svcs == nil || svcs.Providers == nil {
			applySelection(provName, modelID, sessionID, "")
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
			defer cancel()

			req := &providerv1.GuardRequest{
				Provider: provName,
				Model:    modelID,
			}
			if sessionID != "" {
				req.From = curSess.Model
			} else {
				req.Setting = "model"
			}
			gResp, err := svcs.Providers.Guard(bg, req)
			if err != nil {
				notify(rt.DescribeError(err).Message)
				return
			}
			if gResp != nil && gResp.GetNever() {
				msg := strings.TrimSpace(gResp.GetText())
				if msg == "" {
					msg = "Model is not permitted for this configuration."
				}
				notify(msg)
				return
			}
			if gResp != nil && len(gResp.GetWarnings()) > 0 {
				setGuardDlg(&modelPickerGuard{
					Provider:  provName,
					Model:     modelID,
					SessionID: sessionID,
					Resp:      gResp,
				})
				return
			}
			tok := ""
			if gResp != nil {
				tok = gResp.GetToken()
			}
			applySelection(provName, modelID, sessionID, tok)
		}()
	}

	overlay := func(t style.Theme) element.Node {
		if guardDlg == nil || guardDlg.Resp == nil {
			return nil
		}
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
			line := strings.TrimPrefix(strings.TrimSpace(w.GetTitle())+": "+strings.TrimSpace(w.GetText()), ": ")
			if line != "" {
				body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
					component.Text(line, style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				))
			}
		}
		acts := []element.Node{
			kit.SecondaryBtn("chat-model-guard-cancel", "Cancel", style.ToneAuto, func() { setGuardDlg(nil) }),
		}
		if gResp.GetLasting() {
			acts = append(acts, kit.SecondaryBtn("chat-model-guard-always", "Always allow", style.ToneAuto, func() {
				setGuardDlg(nil)
				svcs := r.Services()
				go func() {
					if svcs != nil && svcs.Providers != nil {
						bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
						_, err := svcs.Providers.Allow(bg, &providerv1.AllowRequest{Provider: gp.Provider, Model: gp.Model})
						cancel()
						if err != nil {
							notify(rt.DescribeError(err).Message)
							return
						}
					}
					applySelection(gp.Provider, gp.Model, gp.SessionID, gResp.GetToken())
				}()
			}))
		}
		acts = append(acts, kit.PrimaryBtn("chat-model-guard-use", "Use anyway", style.Warning, func() {
			setGuardDlg(nil)
			applySelection(gp.Provider, gp.Model, gp.SessionID, gResp.GetToken())
		}))
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "chat-model-guard-dialog",
			Title:    title,
			MaxWidth: 62,
			OnClose:  func() { setGuardDlg(nil) },
			Actions:  acts,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	}

	return chatModelsState{
		Groups:  groups,
		Loading: loading,
		Err:     errText,
		Refresh: func() { load(true) },
		Select:  selectModel,
		Overlay: overlay,
		CloseOverlay: func() bool {
			if guardDlg != nil {
				setGuardDlg(nil)
				return true
			}
			return false
		},
	}
}

func findProviderByName(provs []*providerv1.Provider, name string) *providerv1.Provider {
	for _, pr := range provs {
		if pr != nil && pr.GetName() == name {
			return pr
		}
	}
	return nil
}

func fallbackModelOptions(pr *providerv1.Provider) []chat.ModelOption {
	if pr == nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []chat.ModelOption
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, chat.ModelOption{ID: id})
	}
	for _, m := range pr.GetModels() {
		add(m)
	}
	add(pr.GetDefaultModel())
	return out
}

func buildModelOptions(resp *providerv1.ModelsResponse, pr *providerv1.Provider) []chat.ModelOption {
	seen := make(map[string]bool)
	var out []chat.ModelOption
	if resp != nil {
		for _, m := range resp.GetDetails() {
			if m == nil {
				continue
			}
			id := strings.TrimSpace(m.GetId())
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, chat.ModelOption{
				ID:        id,
				Title:     strings.TrimSpace(m.GetTitle()),
				Note:      strings.TrimSpace(m.GetNote()),
				Abilities: strings.TrimSpace(m.GetAbilities()),
				Context:   m.GetContext(),
				Canonical: strings.TrimSpace(m.GetCanonical()),
			})
		}
		for _, raw := range resp.GetModels() {
			id := strings.TrimSpace(raw)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, chat.ModelOption{ID: id})
		}
	}
	if len(out) == 0 {
		return fallbackModelOptions(pr)
	}
	return out
}
