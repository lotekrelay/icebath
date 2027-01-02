package views

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	codexappserverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/codexappserver/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const codexProgram = "codex"

type codexData struct {
	Rev             uint64
	Loading         bool
	Status          *codexappserverv1.StatusResponse
	Extras          *codexappserverv1.ExtrasResponse
	Used            *codexappserverv1.UseResponse
	Err             string
	InstallBusy     bool
	InstallProgress string
	InstallErr      string
}

// CodexPanelProps configures the Codex app section of the Models view.
type CodexPanelProps struct {
	Runtime    *rt.Runtime
	RefreshRev int
	OnNavigate func(nav.Route)
	OnChanged  func()
	OnConfirm  func(*confirmModelAction)
	OnSignIn   func(engines.SignInRequest)
	OnNotice   func(string)
}

// CodexPanel shows the Codex program, its account and extras, and switches providers to it.
var CodexPanel = component.New(func(c *state.Ctx, p CodexPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sessSnap := state.Use(c, p.Runtime.SessionStore)
	storeRef := state.UseRef(c, state.NewStore(codexData{Loading: true}))
	muRef := state.UseRef(c, &sync.Mutex{})
	seqRef := state.UseRef(c, &atomic.Uint64{})
	reloadCancelRef := state.UseRef(c, context.CancelFunc(nil))
	installCancelRef := state.UseRef(c, context.CancelFunc(nil))
	scope, setScope := state.UseState(c, "profile")
	data := state.Use(c, storeRef.Current)

	updateData := func(fn func(*codexData)) {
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

	svcs := p.Runtime.Services()
	reload := func() {
		if svcs == nil || svcs.CodexApp == nil {
			updateData(func(d *codexData) { d.Loading = false })
			return
		}
		seq := seqRef.Current.Add(1)
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 45*time.Second)
		muRef.Current.Lock()
		prev := reloadCancelRef.Current
		reloadCancelRef.Current = cancel
		muRef.Current.Unlock()
		if prev != nil {
			prev()
		}
		updateData(func(d *codexData) { d.Loading, d.Err = true, "" })
		go func() {
			defer cancel()
			resp, err := svcs.CodexApp.Status(bg, &codexappserverv1.StatusRequest{Look: true, Account: true})
			if seqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			if err != nil {
				updateData(func(d *codexData) { d.Loading, d.Err = false, rt.DescribeError(err).Message })
				return
			}
			updateData(func(d *codexData) { d.Status = resp })
			// Extras starts the program, so it is read only when the program can run.
			var extras *codexappserverv1.ExtrasResponse
			if resp.GetProblem() == "" {
				if extras, err = svcs.CodexApp.Extras(bg, &codexappserverv1.ExtrasRequest{}); err != nil {
					extras = &codexappserverv1.ExtrasResponse{Problem: rt.DescribeError(err).Message}
				}
			}
			if seqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			updateData(func(d *codexData) { d.Loading, d.Extras = false, extras })
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		reload()
		return func() {
			seqRef.Current.Add(1)
			muRef.Current.Lock()
			rc := reloadCancelRef.Current
			reloadCancelRef.Current = nil
			ic := installCancelRef.Current
			installCancelRef.Current = nil
			muRef.Current.Unlock()
			if rc != nil {
				rc()
			}
			if ic != nil {
				ic()
			}
		}
	}, state.On(p.Runtime, p.RefreshRev, shellSnap.Profile))

	installCodex := func() {
		if svcs == nil || svcs.Packages == nil || data.InstallBusy {
			return
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
		muRef.Current.Lock()
		prevInstall := installCancelRef.Current
		installCancelRef.Current = cancel
		muRef.Current.Unlock()
		if prevInstall != nil {
			prevInstall()
		}
		updateData(func(d *codexData) {
			d.InstallBusy = true
			d.InstallProgress = "Starting Codex install..."
			d.InstallErr = ""
		})
		go func() {
			defer cancel()
			stream, err := svcs.Packages.Install(bg, &packagesv1.InstallRequest{Names: []string{codexProgram}})
			if err != nil {
				msg := rt.DescribeError(err).Message
				updateData(func(d *codexData) { d.InstallBusy, d.InstallErr = false, msg })
				notice(msg)
				return
			}
			defer stream.Close()
			var done *packagesv1.Done
			var refusal string
			var failed []string
			var streamErr error
			for {
				ev, rerr := stream.Receive()
				if rerr != nil {
					if !errors.Is(rerr, io.EOF) {
						streamErr = rerr
					}
					break
				}
				if pr := ev.GetProgress(); pr != nil {
					txt := strings.TrimSpace(pr.GetText())
					if txt == "" && pr.GetTotal() > 0 {
						txt = fmt.Sprintf("Downloading Codex: %s / %s", kit.FormatBytes(pr.GetDone()), kit.FormatBytes(pr.GetTotal()))
					}
					if txt != "" {
						updateData(func(d *codexData) { d.InstallProgress = txt })
					}
				} else if ln := ev.GetLine(); ln != nil && strings.TrimSpace(ln.GetText()) != "" {
					updateData(func(d *codexData) { d.InstallProgress = strings.TrimSpace(ln.GetText()) })
				}
				if stp := ev.GetStep(); stp != nil && !stp.GetOk() {
					failed = append(failed, strings.TrimSpace(stp.GetName()+": "+stp.GetDetail()))
				}
				if ref := strings.TrimSpace(ev.GetRefusal()); ref != "" {
					refusal = ref
				}
				if dn := ev.GetDone(); dn != nil {
					done = dn
					for _, stp := range dn.GetFailed() {
						failed = append(failed, strings.TrimSpace(stp.GetName()+": "+stp.GetDetail()))
					}
				}
			}
			if bg.Err() == context.Canceled {
				updateData(func(d *codexData) { d.InstallBusy, d.InstallProgress = false, "" })
				notice("Canceled Codex install.")
				return
			}
			if streamErr != nil {
				msg := rt.DescribeError(streamErr).Message
				updateData(func(d *codexData) { d.InstallBusy, d.InstallErr = false, msg })
				notice(msg)
				return
			}
			if !done.GetOk() {
				msg := cmp.Or(refusal, strings.TrimSpace(done.GetError()), strings.Join(failed, "; "), "Codex install failed.")
				updateData(func(d *codexData) { d.InstallBusy, d.InstallErr = false, msg })
				notice(msg)
				return
			}
			updateData(func(d *codexData) { d.InstallBusy, d.InstallProgress, d.InstallErr = false, "", "" })
			notice("Codex installed.")
			reload()
		}()
	}

	use := func(name string, on bool) {
		if svcs == nil || svcs.CodexApp == nil {
			return
		}
		targetSession := ""
		if scope == "session" {
			targetSession = sessSnap.SessionID
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.CodexApp.Use(bg, &codexappserverv1.UseRequest{Provider: name, Session: targetSession, On: on})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			updateData(func(d *codexData) { d.Used = resp })
			notice(resp.GetNote())
			reload()
			p.OnChanged()
		}()
	}

	var headActs []element.Node
	if data.Loading && data.Status != nil {
		headActs = append(headActs, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
	}
	if p.OnNavigate != nil {
		headActs = append(headActs,
			kit.SecondaryBtn("codex-settings", "Settings", style.ToneAuto, func() {
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: "codex_app"})
			}),
			kit.SecondaryBtn("codex-programs", "Programs", style.ToneAuto, func() {
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "programs", Target: "programs"})
			}),
		)
	}
	headActs = append(headActs, kit.SecondaryBtn("codex-refresh", "Refresh", style.ToneAuto, reload))
	nodes := []element.Node{kit.SectionHead(t, "Codex app", "Run provider sessions through the Codex CLI", headActs...)}
	if data.Err != "" {
		nodes = append(nodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if data.InstallErr != "" {
		nodes = append(nodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.InstallErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	st := data.Status
	if st == nil {
		if data.Loading {
			nodes = append(nodes, kit.LoadingRow(t, "Checking Codex..."))
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
	}

	// Program and its own account
	dot := t.Success
	meta := []string{}
	if st.GetVersion() != "" {
		meta = append(meta, st.GetVersion())
	}
	if st.GetManaged() {
		meta = append(meta, "managed")
	}
	if least := strings.TrimSpace(st.GetLeast()); least != "" {
		meta = append(meta, "min "+least)
	}
	desc := st.GetProgram()
	if st.GetProblem() != "" {
		dot, desc = t.Warning, st.GetProblem()
	}
	var progActs []element.Node
	if (st.GetProgram() == "" || st.GetProblem() != "") && svcs != nil && svcs.Packages != nil {
		if data.InstallBusy {
			progActs = append(progActs, kit.SecondaryBtn("codex-install-cancel", "Cancel", style.Danger, func() {
				muRef.Current.Lock()
				cancel := installCancelRef.Current
				muRef.Current.Unlock()
				if cancel != nil {
					cancel()
				}
			}))
		} else {
			progActs = append(progActs, kit.PrimaryBtn("codex-install", "Install Codex", style.Primary, installCodex))
		}
	}
	progRows := []element.Node{kit.DotListRow(t, dot, "Codex", strings.Join(meta, " · "), desc, progActs...)}
	if data.InstallBusy && data.InstallProgress != "" {
		progRows = append(progRows, kit.LoadingRow(t, data.InstallProgress))
	}
	if signInSrc := strings.TrimSpace(st.GetSignIn()); signInSrc != "" {
		srcLabel := signInSrc
		switch signInSrc {
		case "codex":
			srcLabel = "Codex account"
		case "icebath":
			srcLabel = "Icebath account"
		}
		progRows = append(progRows, kit.ListRow(t, "Authentication source", "", srcLabel))
	}
	if st.GetProblem() == "" {
		acc := st.GetAccount()
		accDot, accMeta, accDesc := t.FGDisabled, "Signed out", st.GetAccountProblem()
		var acts []element.Node
		if acc.GetSigned() {
			accDot, accMeta = t.Success, "Signed in"
			if accDesc == "" {
				accDesc = acc.GetSaid()
			}
		}
		for _, l := range acc.GetLimits() {
			limit := fmt.Sprintf("%d%% used", l.GetUsed())
			if l.GetMinutes() > 0 {
				limit = kit.FormatDurationShort(time.Duration(l.GetMinutes())*time.Minute) + " limit " + limit
			}
			if l.GetResets() != nil {
				limit += " (resets " + l.GetResets().AsTime().Local().Format("Jan 2 15:04") + ")"
			}
			accMeta += " · " + limit
		}
		if acc.GetKind() != "" {
			if p.OnSignIn != nil {
				acts = append(acts, kit.SecondaryBtn("codex-signin-again", "Sign in again", style.ToneAuto, func() {
					p.OnSignIn(engines.SignInRequest{Kind: icebath.SignInProgram, Name: codexProgram, Title: "Codex"})
				}))
			}
			if svcs != nil && svcs.SignIn != nil {
				acts = append(acts, kit.SecondaryBtn("codex-signout", "Sign out", style.ToneAuto, func() {
					p.OnConfirm(&confirmModelAction{
						ID:      "codex-signout-confirm",
						Title:   "Sign out of Codex?",
						Message: "Removes the saved sign-in from Codex.",
						Label:   "Sign out",
						Run: func() {
							go func() {
								if svcs == nil || svcs.SignIn == nil {
									notice("Sign-in service is unavailable.")
									return
								}
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
								defer cancel()
								resp, err := svcs.SignIn.SignOut(bg, &signinv1.SignOutRequest{
									Subject: &signinv1.Subject{Kind: icebath.SignInProgram, Name: codexProgram},
								})
								if err != nil {
									notice(rt.DescribeError(err).Message)
									return
								}
								notice(resp.GetSaid())
								reload()
							}()
						},
					})
				}))
			}
		} else if !acc.GetSigned() && p.OnSignIn != nil {
			acts = append(acts, kit.SecondaryBtn("codex-signin", "Sign in", style.ToneAuto, func() {
				p.OnSignIn(engines.SignInRequest{Kind: icebath.SignInProgram, Name: codexProgram, Title: "Codex"})
			}))
		}
		progRows = append(progRows, kit.DotListRow(t, accDot, "Codex account", accMeta, accDesc, acts...))
	}
	if st.GetFolder() != "" {
		progRows = append(progRows, kit.ListRow(t, "Data folder", "", st.GetFolder()))
	}
	nodes = append(nodes, kit.GroupCard(t, "Program", "", nil, progRows...))

	// Per-provider routing
	var provRows []element.Node
	if sessSnap.SessionID != "" {
		provRows = append(provRows, kit.SettingRow(t, "Apply changes to", "", "Switch routing for the whole profile or only the active session.",
			kit.SegmentedBar("codex-scope", []kit.SegmentOption{
				{Label: "Profile", Value: "profile"},
				{Label: "Current session", Value: "session"},
			}, scope, setScope), false))
	}
	for _, pr := range st.GetProviders() {
		prov := pr
		via := "icebath agent"
		if prov.GetOn() {
			via = "Codex app"
		}
		provRows = append(provRows, kit.ListRow(t, prov.GetTitle(), via, "", component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "codex-use-" + prov.GetName(), Tooltip: "Run sessions through Codex"},
				Value: state.Bind(prov.GetOn(), func(on bool) { use(prov.GetName(), on) }),
			},
		})))
	}
	if data.Used != nil {
		if data.Used.GetSandbox() != "" {
			provRows = append(provRows, kit.ListRow(t, "Codex sandbox", data.Used.GetSandbox()+" · approvals: "+data.Used.GetAsks(), ""))
		}
		for _, line := range data.Used.GetLines() {
			if strings.TrimSpace(line) != "" {
				provRows = append(provRows, component.Text(line, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
		}
	}
	if card := kit.GroupCard(t, "Providers", "", nil, provRows...); card != nil {
		nodes = append(nodes, card)
	} else {
		nodes = append(nodes, kit.EmptyState(t, "No providers configured", "Add a provider to run it through Codex", nil))
	}

	var liveRows []element.Node
	for _, l := range st.GetLive() {
		lDot, lMeta := t.FGSecondary, "idle"
		if l.GetWorking() {
			lDot, lMeta = t.Success, "working"
		}
		if l.GetPid() > 0 {
			lMeta += fmt.Sprintf(" · PID %d", l.GetPid())
		}
		if l.GetWindow() > 0 {
			lMeta += fmt.Sprintf(" · %s of %s tokens", toolsFormatInt(l.GetTokens()), toolsFormatInt(l.GetWindow()))
		}
		if l.GetCompactions() > 0 {
			lMeta += " · " + kit.Plural(int(l.GetCompactions()), "compaction", "compactions")
		}
		var lDesc []string
		if l.GetModel() != "" {
			lDesc = append(lDesc, l.GetModel())
		}
		if l.GetThread() != "" {
			lDesc = append(lDesc, "thread "+l.GetThread())
		}
		if l.GetServed() != nil {
			lDesc = append(lDesc, "last used "+l.GetServed().AsTime().Local().Format("Jan 2 15:04"))
		}
		liveRows = append(liveRows, kit.DotListRow(t, lDot, l.GetSession(), lMeta, strings.Join(lDesc, " · ")))
	}
	if card := kit.GroupCard(t, "Running sessions", "", nil, liveRows...); card != nil {
		nodes = append(nodes, card)
	}

	// Plugins and MCP servers from Codex and from this profile
	var extraRows []element.Node
	if msg := data.Extras.GetProblem(); msg != "" {
		extraRows = append(extraRows, kit.StatusRow(t.Warning, t.FGSecondary, msg))
	}
	for _, pl := range data.Extras.GetPlugins() {
		pDot, pMeta := t.FGDisabled, "plugin · off"
		if pl.GetEnabled() {
			pDot, pMeta = t.Success, "plugin"
		}
		pDesc := ""
		if !pl.GetUsable() {
			pDot, pDesc = t.Warning, pl.GetAvailability()
		}
		extraRows = append(extraRows, kit.DotListRow(t, pDot, pl.GetId(), pMeta, pDesc))
	}
	for _, s := range data.Extras.GetServers() {
		sDot := t.Success
		if s.GetFailure() != "" {
			sDot = t.Danger
		}
		metaParts := []string{"MCP server", kit.Plural(int(s.GetTools()), "tool", "tools")}
		if stVal := strings.TrimSpace(s.GetState()); stVal != "" {
			metaParts = append(metaParts, stVal)
		}
		if authVal := strings.TrimSpace(s.GetAuth()); authVal != "" {
			metaParts = append(metaParts, "auth: "+authVal)
		}
		extraRows = append(extraRows, kit.DotListRow(t, sDot, s.GetName(), strings.Join(metaParts, " · "), s.GetFailure()))
	}
	ho := st.GetHandover()
	if ho.GetProblem() != "" {
		extraRows = append(extraRows, kit.StatusRow(t.Warning, t.FGSecondary, ho.GetProblem()))
	}
	for _, s := range ho.GetHanded() {
		extraRows = append(extraRows, kit.DotListRow(t, t.Success, s.GetName(), "profile MCP server", strings.Join(s.GetDropped(), " ")))
	}
	for _, s := range ho.GetKept() {
		extraRows = append(extraRows, kit.DotListRow(t, t.FGSecondary, s.GetName(), "profile MCP server · run by icebath", s.GetReason()))
	}
	if len(ho.GetOwned()) > 0 {
		extraRows = append(extraRows, kit.ListRow(t, "Codex-owned servers", "", strings.Join(ho.GetOwned(), ", ")))
	}
	if len(ho.GetReady()) > 0 {
		extraRows = append(extraRows, kit.ListRow(t, "Enabled plugins", "", strings.Join(ho.GetReady(), ", ")))
	}
	if len(ho.GetOff()) > 0 {
		offNames := make([]string, 0, len(ho.GetOff()))
		for _, pl := range ho.GetOff() {
			offNames = append(offNames, cmp.Or(pl.GetId(), pl.GetName()))
		}
		extraRows = append(extraRows, kit.ListRow(t, "Disabled plugins", "", strings.Join(offNames, ", ")))
	}
	if card := kit.GroupCard(t, "Plugins and MCP servers", "", nil, extraRows...); card != nil {
		nodes = append(nodes, card)
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})
