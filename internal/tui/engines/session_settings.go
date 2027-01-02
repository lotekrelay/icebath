package engines

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const (
	keyEffort  = "agent.reasoning_effort"
	keySpeed   = "agent.service_tier"
	keyBusy    = "agent.busy_input_mode"
	keyMixture = "agent.moa.active_preset"
	keyEdits   = "tools.edit_approval"
)

type sessionSettingsData struct {
	Rev       uint64
	Loaded    bool
	Busy      int // changes in flight
	Err       string
	Said      string
	SaidErr   bool
	Chat      *agentv1.ChatResponse
	Session   *sessionsv1.Session
	Overrides map[string]any
	Settings  map[string]*configv1.Setting
	Providers []*providerv1.Provider
	RetryAt   time.Time

	FallbackBusy bool
	Fallbacks    *agentv1.CheckFallbacksResponse

	Workdir   *agentv1.WorkdirResponse
	Worktrees []*agentv1.SessionWorktree
	Battery     *agentv1.BatteryResponse
	Env         *agentv1.ReloadEnvResponse
	Visit       *agentv1.VisitResponse
	VisitLoaded bool
}

// setting returns a loaded setting, nil when it could not be read.
func (d sessionSettingsData) setting(key string) *configv1.Setting { return d.Settings[key] }

// value returns the session's own value of a setting, else the profile's.
func (d sessionSettingsData) value(key string) (val string, own bool) {
	if v, ok := d.Overrides[key].(string); ok {
		return v, true
	}
	return strings.Trim(d.setting(key).GetValue(), `"'`), false
}

// sessionOverrides reads the session's own setting values from its model_config record.
func sessionOverrides(s *sessionsv1.Session) map[string]any {
	var rec struct {
		Settings struct {
			Values map[string]any `json:"values"`
		} `json:"_settings"`
	}
	if raw := s.GetModelConfig(); raw == "" || json.Unmarshal([]byte(raw), &rec) != nil {
		return nil
	}
	return rec.Settings.Values
}

// sessionChange applies one change to the session with the given ID and returns the server's message.
type sessionChange func(ctx context.Context, svcs *rt.Services, id string) (string, error)

// SessionSettingsDialogProps configures the per-session settings dialog.
type SessionSettingsDialogProps struct {
	Runtime *rt.Runtime
	OnClose func()
}

// SessionSettingsDialog edits the settings of the open session, or of a new one when none is open.
var SessionSettingsDialog = component.New(func(c *state.Ctx, p SessionSettingsDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	curApp := state.Use(c, app.Current)
	shell := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)
	storeRef := state.UseRef(c, state.NewStore(sessionSettingsData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	seqRef := state.UseRef(c, 0)
	changeRef := state.UseRef(c, &sync.Mutex{})

	section, setSection := state.UseState(c, "settings")
	span, setSpan := state.UseState(c, "all")
	modelOpen, setModelOpen := state.UseState(c, false)
	laxerEdits, setLaxerEdits := state.UseState(c, "")

	update := func(fn func(*sessionSettingsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	// Results show in the dialog, because a toast would cover its controls.
	report := func(msg string, err error) {
		if err != nil {
			msg = rt.DescribeError(err).Message
		}
		update(func(d *sessionSettingsData) { d.Said, d.SaidErr = strings.TrimSpace(msg), err != nil })
	}
	closeDialog := func() {
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	reload := func(sid string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Agent == nil {
			update(func(d *sessionSettingsData) { d.Loaded, d.Err = true, "Disconnected from server" })
			return
		}
		muRef.Current.Lock()
		seqRef.Current++
		seq := seqRef.Current
		muRef.Current.Unlock()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var next sessionSettingsData
			var chatErr error
			var setMu sync.Mutex
			next.Settings = map[string]*configv1.Setting{}

			wg.Go(func() { next.Chat, chatErr = svcs.Agent.Chat(bg, &agentv1.ChatRequest{SessionId: sid}) })
			wg.Go(func() {
				if resp, err := svcs.Providers.List(bg, &providerv1.ListRequest{}); err == nil {
					next.Providers = resp.GetProviders()
				}
			})
			for _, key := range []string{keyEffort, keySpeed, keyBusy, keyMixture, keyEdits} {
				wg.Go(func() {
					if resp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: key}); err == nil {
						setMu.Lock()
						next.Settings[key] = resp.GetSetting()
						setMu.Unlock()
					}
				})
			}
			wg.Go(func() { next.Battery, _ = svcs.Agent.Battery(bg, &agentv1.BatteryRequest{}) })
			if sid != "" {
				wg.Go(func() {
					if resp, err := svcs.Sessions.Get(bg, &sessionsv1.GetRequest{Id: sid}); err == nil {
						next.Session = resp.GetSession()
						next.Overrides = sessionOverrides(next.Session)
					}
				})
				wg.Go(func() { next.Workdir, _ = svcs.Agent.Workdir(bg, &agentv1.WorkdirRequest{SessionId: sid}) })
				wg.Go(func() {
					if resp, err := svcs.Agent.Worktrees(bg, &agentv1.WorktreesRequest{SessionId: sid}); err == nil {
						next.Worktrees = resp.GetWorktrees()
					}
				})
			}
			wg.Wait()
			update(func(d *sessionSettingsData) {
				if seqRef.Current != seq {
					return
				}
				d.Loaded, d.Err = true, ""
				if chatErr != nil {
					d.Err = rt.DescribeError(chatErr).Message
				}
				d.Chat, d.Session, d.Overrides, d.Settings, d.Providers = next.Chat, next.Session, next.Overrides, next.Settings, next.Providers
				d.Battery, d.Workdir, d.Worktrees = next.Battery, next.Workdir, next.Worktrees
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reload(sess.SessionID)
		return nil
	}, state.On(p.Runtime, shell.Profile, sess.SessionID, sess.Provider, sess.Model, sess.Effort, sess.Speed, sess.BusyMode))

	state.UseEffect(c, func() state.Cleanup {
		setModelOpen(false)
		setLaxerEdits("")
		update(func(d *sessionSettingsData) { d.RetryAt = time.Time{}; d.Fallbacks = nil; d.Env = nil })
		return nil
	}, state.On(shell.Profile, sess.SessionID))

	// Activity follows the picked time span.
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if sess.SessionID == "" || svcs == nil || svcs.Agent == nil {
			update(func(d *sessionSettingsData) { d.Visit = nil; d.VisitLoaded = true })
			return nil
		}
		update(func(d *sessionSettingsData) { d.VisitLoaded = false })
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		req := &agentv1.VisitRequest{SessionId: sess.SessionID}
		switch span {
		case "hour":
			req.Since = timestamppb.New(time.Now().Add(-time.Hour))
		case "day":
			req.Since = timestamppb.New(time.Now().Add(-24 * time.Hour))
		}
		go func() {
			defer cancel()
			resp, err := svcs.Agent.Visit(bg, req)
			if errors.Is(bg.Err(), context.Canceled) {
				return
			}
			if err != nil {
				update(func(d *sessionSettingsData) { d.Visit = nil; d.VisitLoaded = true })
				report("", err)
				return
			}
			update(func(d *sessionSettingsData) { d.Visit = resp; d.VisitLoaded = true })
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, sess.SessionID, sess.Busy, span))

	// change runs fn on the open session. With none open it creates and opens one first.
	change := func(fn sessionChange) {
		svcs := p.Runtime.Services()
		cli := p.Runtime.Client()
		if svcs == nil || svcs.Agent == nil || cli == nil {
			report("", errors.New("Disconnected from server"))
			return
		}
		id := sess.SessionID
		update(func(d *sessionSettingsData) { d.Busy++ })
		go func() {
			changeRef.Current.Lock()
			defer changeRef.Current.Unlock()
			defer update(func(d *sessionSettingsData) { d.Busy-- })
			if id == "" {
				id = p.Runtime.ActiveSessionID() // an earlier change may have opened it
			}
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			if id == "" {
				req := &sessionsv1.CreateRequest{Directory: p.Runtime.CWD(), RequestId: rand.Text()}
				if env, err := cli.Environment(bg, ""); err == nil && env != nil {
					env.Create(req)
				}
				resp, err := svcs.Sessions.Create(bg, req)
				if err != nil {
					report("", err)
					return
				}
				id = resp.GetSession().GetId()
				p.Runtime.OpenSession(id)
				go p.Runtime.RefreshSessions()
			}
			report(fn(bg, svcs, id))
			reload(id)
		}()
	}

	setEdits := func(policy string, clear bool) {
		change(func(ctx context.Context, svcs *rt.Services, id string) (string, error) {
			got, err := svcs.Sessions.Get(ctx, &sessionsv1.GetRequest{Id: id})
			if err != nil {
				return "", err
			}
			resp, err := p.Runtime.Client().SetEdits(ctx, got.GetSession(), &agentv1.SetEditsRequest{Policy: policy, Clear: clear, RequestId: rand.Text()})
			if err != nil {
				return "", err
			}
			// The server's message names the raw policy value, so use its title from live store state.
			title := optionTitle(storeRef.Current.Get().setting(keyEdits), resp.GetPolicy())
			if !resp.GetOwn() {
				return "Edit approval reset to " + title + " in this session.", nil
			}
			return "Edit approval is now " + title + " in this session.", nil
		})
	}

	var body []element.Node
	var spinner element.Node
	if data.Busy > 0 {
		spinner = component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}})
	}
	subHeader := component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
		kit.SegmentedBar("sessset-tab", []kit.SegmentOption{
			{Label: "Settings", Value: "settings"},
			{Label: "Account", Value: "account"},
			{Label: "Session info", Value: "info"},
		}, section, func(next string) {
			setSection(next)
			report("", nil)
		}),
		spinner,
	)
	if data.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	switch {
	case !data.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading session settings..."))
	case data.Chat == nil:
	case section == "account":
		body = append(body, renderSessionAccountSection(t, p, sess, data, update, change, report)...)
	case section == "info":
		body = append(body, renderSessionInfoSection(t, curApp, p, sess.SessionID, data, update, change, report, span, setSpan)...)
	default:
		body = append(body, renderSessionSettingsSection(t, sess.SessionID, data, change, func() { setModelOpen(true) }, func(policy string) {
			order := data.setting(keyEdits).GetConsentOrder()
			cur, _ := data.value(keyEdits)
			curIdx := slices.Index(order, cur)
			nextIdx := slices.Index(order, policy)
			if curIdx >= 0 && nextIdx > curIdx {
				setLaxerEdits(policy)
				return
			}
			setEdits(policy, false)
		}, func() { setEdits("", true) })...)
	}

	subtitle := "New session"
	if sess.SessionID != "" {
		if subtitle = sess.Title; subtitle == "" {
			subtitle = "Untitled session"
		}
	}
	saidFG := t.FGSecondary
	if data.SaidErr {
		saidFG = t.Danger
	}
	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "session-settings-dialog",
		Title:      "Session settings",
		Subtitle:   subtitle,
		SubHeader:  subHeader,
		MaxWidth:   88,
		Height:     sessionDialogHeight(vp),
		OnClose:    closeDialog,
		FooterLeft: component.Text(data.Said, style.Style{FG: saidFG, MinHeight: style.Cells(1), FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
		Actions: []element.Node{
			kit.SecondaryBtn("sessset-close", "Close", style.ToneAuto, closeDialog),
		},
	}, kit.KeyedScrollBody("sessset-"+section, false, body...))}

	if modelOpen {
		nodes = append(nodes, sessionModelDialog(sessionModelDialogProps{
			Runtime:   p.Runtime,
			Chat:      data.Chat,
			Providers: data.Providers,
			OnClose:   func() { setModelOpen(false) },
			OnApply: func(req *agentv1.SetModelRequest) {
				setModelOpen(false)
				change(func(ctx context.Context, svcs *rt.Services, id string) (string, error) {
					req.SessionId = id
					resp, err := svcs.Agent.SetModel(ctx, req)
					return resp.GetSaid(), err
				})
			},
		}))
	}
	if laxerEdits != "" {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "sessset-edits-confirm",
			Title:        "Relax edit approval?",
			Message:      data.setting(keyEdits).GetConsent(),
			ConfirmLabel: "Allow",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setLaxerEdits("") },
			OnConfirm: func() {
				setLaxerEdits("")
				setEdits(laxerEdits, false)
			},
		}))
	}
	return element.Fragment(nodes...)
})

// sessionRows renders one titled group of rows separated by hairlines.
func sessionRows(t style.Theme, title string, rows ...element.Node) element.Node {
	var nodes []element.Node
	if title != "" {
		nodes = append(nodes,
			component.Text(title, style.Style{FG: t.FGSecondary, Attrs: style.Bold, Padding: style.Edges{Bottom: 1}}),
		)
	}
	for i, r := range rows {
		if i > 0 {
			nodes = append(nodes, kit.Hairline(t, 1))
		}
		nodes = append(nodes, r)
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, nodes...)
}

// sessionSelect renders the select of one setting row with an optional Reset button before it.
func sessionSelect(id, value, placeholder string, disabled bool, opts []component.Choice[string], onPick func(string), onReset func()) *element.Element {
	sel := component.Select(component.SelectProps[string]{
		Field: component.Field[string]{
			Props: component.Props{ID: id, Width: style.Cells(26), Disabled: disabled},
			Value: state.Bind(value, func(next string) {
				if next != "" && next != value {
					onPick(next)
				}
			}),
		},
		Choices:     component.Choices[string]{Options: opts},
		Placeholder: placeholder,
	})
	var reset element.Node
	if onReset != nil {
		reset = kit.SecondaryBtn(id+"-reset", "Reset", style.ToneAuto, onReset)
	}
	return kit.MarkTall(component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, reset, sel))
}

// settingChoices lists the options of a setting, leaving out the values in skip.
func settingChoices(s *configv1.Setting, skip ...string) []component.Choice[string] {
	var out []component.Choice[string]
	for _, o := range s.GetOptions() {
		if o.GetValue() == "" || slices.Contains(skip, o.GetValue()) {
			continue
		}
		out = append(out, component.Choice[string]{Item: component.Item{Label: optionTitle(s, o.GetValue())}, Value: o.GetValue()})
	}
	return out
}

// optionTitle returns the title of a setting's option, or the value itself.
func optionTitle(s *configv1.Setting, value string) string {
	for _, o := range s.GetOptions() {
		if o.GetValue() == value && o.GetTitle() != "" {
			return o.GetTitle()
		}
	}
	return value
}

func overrideMeta(own bool) string {
	if own {
		return "this session"
	}
	return ""
}

func renderSessionSettingsSection(
	t style.Theme,
	sid string,
	data sessionSettingsData,
	change func(sessionChange),
	onModel func(),
	onEdits func(string),
	onEditsReset func(),
) []element.Node {
	chat := data.Chat
	var out []element.Node
	if !chat.GetReady() && chat.GetUnready() != "" {
		out = append(out, kit.TintPanel(t, style.Warning, 2, 0,
			component.Text(chat.GetUnready(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
		))
	}
	resetIf := func(own bool, fn sessionChange) func() {
		if !own {
			return nil
		}
		return func() { change(fn) }
	}
	var rows []element.Node

	// Model
	modelDesc := "No model configured"
	if chat.GetModel() != "" {
		modelDesc = chat.GetModel()
		if chat.GetProviderTitle() != "" {
			modelDesc = chat.GetProviderTitle() + " · " + modelDesc
		}
	}
	modelMeta := overrideMeta(chat.GetOwnModel())
	if once := chat.GetModelOnce(); once != "" {
		modelMeta = "next reply: " + once
	}
	modelBtns := component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}
	modelCtl := []element.Node{}
	if chat.GetOwnModel() || chat.GetModelOnce() != "" {
		modelCtl = append(modelCtl, kit.SecondaryBtn("sessset-model-reset", "Reset", style.ToneAuto, func() {
			change(func(ctx context.Context, svcs *rt.Services, id string) (string, error) {
				resp, err := svcs.Agent.SetModel(ctx, &agentv1.SetModelRequest{SessionId: id, Clear: true})
				return resp.GetSaid(), err
			})
		}))
	}
	modelCtl = append(modelCtl, kit.SecondaryBtn("sessset-model", "Change", style.ToneAuto, onModel))
	rows = append(rows, kit.SettingRow(t, "Model", modelMeta, modelDesc, kit.MarkTall(component.Row(modelBtns, modelCtl...)), false))

	// Reasoning effort
	effortSetting := data.setting(keyEffort)
	var effortOpts []component.Choice[string]
	for _, e := range chat.GetEfforts() {
		effortOpts = append(effortOpts, component.Choice[string]{Item: component.Item{Label: optionTitle(effortSetting, e)}, Value: e})
	}
	effortDesc := "Controls reasoning depth before replying"
	if len(effortOpts) == 0 {
		effortDesc = "This model has no effort levels"
	}
	setEffort := func(req *agentv1.SetEffortRequest) sessionChange {
		return func(ctx context.Context, svcs *rt.Services, id string) (string, error) {
			req.SessionId = id
			resp, err := svcs.Agent.SetEffort(ctx, req)
			return resp.GetSaid(), err
		}
	}
	effortShown := "Model default"
	if chat.GetEffort() != "" {
		effortShown = optionTitle(effortSetting, chat.GetEffort())
	}
	rows = append(rows, kit.SettingRow(t, "Reasoning effort", overrideMeta(chat.GetOwnEffort()), effortDesc,
		sessionSelect("sessset-effort", chat.GetEffort(), effortShown, len(effortOpts) == 0, effortOpts,
			func(v string) { change(setEffort(&agentv1.SetEffortRequest{Effort: v})) },
			resetIf(chat.GetOwnEffort(), setEffort(&agentv1.SetEffortRequest{Clear: true}))), false))

	// Speed
	speedSetting := data.setting(keySpeed)
	speedDesc := "Faster responses at higher cost"
	if until := chat.GetFastUntil(); until != nil && until.AsTime().After(time.Now()) {
		speedDesc = "Fast until " + until.AsTime().Local().Format("15:04:05")
	} else if s := chat.GetSpeed(); s != "" && s != "normal" && chat.GetTier() == "" && chat.GetModel() != "" {
		speedDesc = "Requests currently run at normal speed"
	}
	setSpeed := func(req *agentv1.SetSpeedRequest) sessionChange {
		return func(ctx context.Context, svcs *rt.Services, id string) (string, error) {
			req.SessionId = id
			resp, err := svcs.Agent.SetSpeed(ctx, req)
			return resp.GetSaid(), err
		}
	}
	rows = append(rows, kit.SettingRow(t, "Speed", overrideMeta(chat.GetOwnSpeed()), speedDesc,
		sessionSelect("sessset-speed", chat.GetSpeed(), optionTitle(speedSetting, chat.GetSpeed()), false, settingChoices(speedSetting),
			func(v string) { change(setSpeed(&agentv1.SetSpeedRequest{Speed: v})) },
			resetIf(chat.GetOwnSpeed(), setSpeed(&agentv1.SetSpeedRequest{Clear: true}))), false))

	// Mixture
	const noMixture = "@none"
	setMixture := func(name string, clear bool) sessionChange {
		return func(ctx context.Context, svcs *rt.Services, id string) (string, error) {
			resp, err := svcs.Agent.SetMixture(ctx, &agentv1.SetMixtureRequest{SessionId: id, Mixture: name, Clear: clear})
			return resp.GetSaid(), err
		}
	}
	mixCur := chat.GetMixture()
	if mixCur == "" {
		mixCur = noMixture
	}
	mixOpts := append([]component.Choice[string]{{Item: component.Item{Label: "None"}, Value: noMixture}}, settingChoices(data.setting(keyMixture))...)
	mixDesc := "Combines advice from several models"
	if len(mixOpts) == 1 {
		mixDesc = "No mixtures configured"
	}
	rows = append(rows, kit.SettingRow(t, "Mixture", overrideMeta(chat.GetOwnMixture()), mixDesc,
		sessionSelect("sessset-mixture", mixCur, chat.GetMixture(), len(mixOpts) == 1, mixOpts,
			func(v string) {
				if v == noMixture {
					v = ""
				}
				change(setMixture(v, false))
			},
			resetIf(chat.GetOwnMixture(), setMixture("", true))), false))

	// Messages while busy
	busySetting := data.setting(keyBusy)
	setBusy := func(mode string, clear bool) sessionChange {
		return func(ctx context.Context, svcs *rt.Services, id string) (string, error) {
			resp, err := svcs.Agent.SetBusy(ctx, &agentv1.SetBusyRequest{SessionId: id, Mode: mode, Clear: clear})
			return resp.GetSaid(), err
		}
	}
	busyDesc := busySetting.GetDescription()
	for _, o := range busySetting.GetOptions() {
		if o.GetValue() == chat.GetBusy() && o.GetDescription() != "" {
			busyDesc = o.GetDescription()
		}
	}
	rows = append(rows, kit.SettingRow(t, "Messages while busy", overrideMeta(chat.GetOwnBusy()), busyDesc,
		sessionSelect("sessset-busy", chat.GetBusy(), optionTitle(busySetting, chat.GetBusy()), false, settingChoices(busySetting),
			func(v string) { change(setBusy(v, false)) },
			resetIf(chat.GetOwnBusy(), setBusy("", true))), false))

	// Edit approval ("off" exists only as a profile setting)
	editSetting := data.setting(keyEdits)
	policy, ownPolicy := data.value(keyEdits)
	editsDesc := editSetting.GetDescription()
	for _, o := range editSetting.GetOptions() {
		if o.GetValue() == policy && o.GetDescription() != "" {
			editsDesc = o.GetDescription()
		}
	}
	var editsReset func()
	if ownPolicy {
		editsReset = onEditsReset
	}
	rows = append(rows, kit.SettingRow(t, "Edit approval", overrideMeta(ownPolicy), editsDesc,
		sessionSelect("sessset-edits", policy, optionTitle(editSetting, policy), false, settingChoices(editSetting, "off"), onEdits, editsReset), false))
	out = append(out, sessionRows(t, "", rows...))

	if sid == "" {
		return out
	}

	// Profile-wide values the server sets through the open session.
	const noEffort = "@unset"
	var profRows []element.Node
	if chat.GetModel() != "" && len(effortOpts) > 0 {
		cur := chat.GetModelEffort()
		if cur == "" {
			cur = noEffort
		}
		opts := append([]component.Choice[string]{{Item: component.Item{Label: "Not set"}, Value: noEffort}}, effortOpts...)
		profRows = append(profRows, kit.SettingRow(t, "Model effort", "", "Reasoning effort for "+chat.GetModel()+" in every session",
			sessionSelect("sessset-model-effort", cur, optionTitle(effortSetting, chat.GetModelEffort()), false, opts, func(v string) {
				change(setEffort(&agentv1.SetEffortRequest{Effort: strings.TrimPrefix(v, noEffort), Clear: v == noEffort, ForModel: true}))
			}, nil), false))
	}
	profSpeed := strings.Trim(speedSetting.GetValue(), `"'`)
	profRows = append(profRows, kit.SettingRow(t, "Default speed", "", "Applies to this session and new sessions",
		sessionSelect("sessset-profile-speed", profSpeed, optionTitle(speedSetting, profSpeed), false, settingChoices(speedSetting), func(v string) {
			change(setSpeed(&agentv1.SetSpeedRequest{Speed: v, Global: true}))
		}, nil), false))
	return append(out, kit.Hairline(t, 1), sessionRows(t, "Profile defaults", profRows...))
}
