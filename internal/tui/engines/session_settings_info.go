package engines

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// renderSessionAccountSection renders the session's provider account, retry after a limit, and fallback models.
func renderSessionAccountSection(
	t style.Theme,
	p SessionSettingsDialogProps,
	sess rt.SessionSnapshot,
	data sessionSettingsData,
	update func(func(*sessionSettingsData)),
	change func(sessionChange),
	report func(string, error),
) []element.Node {
	chat := data.Chat
	var prov *providerv1.Provider
	for _, pr := range data.Providers {
		if pr.GetName() == chat.GetProvider() {
			prov = pr
		}
	}

	var out []element.Node
	if prov == nil {
		out = append(out, kit.EmptyState(t, "No provider connected", "Connect one in Models.", nil))
	} else {
		setAccount := func(req *agentv1.SetAccountRequest) sessionChange {
			return func(ctx context.Context, svcs *rt.Services, id string) (string, error) {
				req.SessionId, req.Provider, req.RequestId = id, prov.GetName(), rand.Text()
				resp, err := svcs.Agent.SetAccount(ctx, req)
				return strings.TrimSpace(resp.GetSaid() + " " + resp.GetWarning()), err
			}
		}
		const providerDefault = "@default"
		opts := []component.Choice[string]{{Item: component.Item{Label: "Provider default"}, Value: providerDefault}}
		if len(prov.GetAccounts()) > 1 {
			opts = append(opts, component.Choice[string]{Item: component.Item{Label: "Rotate accounts"}, Value: "@rotate"})
		}
		for _, a := range prov.GetAccounts() {
			label := a.GetTitle()
			if label == "" {
				label = a.GetName()
			}
			opts = append(opts, component.Choice[string]{Item: component.Item{Label: label}, Value: a.GetName()})
		}
		cur := chat.GetAccount()
		if cur == "" {
			cur = providerDefault
		}
		policy, ownPolicy := data.Overrides["providers."+prov.GetName()+".on_exhausted"].(string)
		if !ownPolicy {
			policy = prov.GetOnExhausted()
		}
		own := chat.GetAccount() != "" || ownPolicy
		clear := func() { change(setAccount(&agentv1.SetAccountRequest{Clear: true})) }
		var reset func()
		if own {
			reset = clear
		}
		desc := prov.GetDisplayName()
		if chat.GetAccountTitle() != "" {
			desc += " · " + chat.GetAccountTitle()
		}
		rows := []element.Node{
			kit.SettingRow(t, "Account", overrideMeta(chat.GetAccount() != ""), desc,
				sessionSelect("sessset-account", cur, chat.GetAccountTitle(), false, opts, func(v string) {
					if v == providerDefault {
						clear()
						return
					}
					change(setAccount(&agentv1.SetAccountRequest{Account: v}))
				}, reset), false),
			kit.SettingRow(t, "Account limit", overrideMeta(ownPolicy), "What happens when the account reaches its limit",
				sessionSelect("sessset-exhausted", policy, "Stop", false, []component.Choice[string]{
					{Item: component.Item{Label: "Stop"}, Value: "fail"},
					{Item: component.Item{Label: "Use next account"}, Value: "rotate"},
				}, func(v string) { change(setAccount(&agentv1.SetAccountRequest{OnExhausted: v})) }, nil), false),
		}
		if sess.SessionID != "" {
			wait := func(now, cancel bool) func() {
				return func() {
					change(func(ctx context.Context, svcs *rt.Services, id string) (string, error) {
						resp, err := svcs.Agent.WaitAccount(ctx, &agentv1.WaitAccountRequest{SessionId: id, Now: now, Cancel: cancel, RequestId: rand.Text()})
						if err != nil {
							return "", err
						}
						at := time.Time{}
						said := ""
						switch resp.GetState() {
						case "armed":
							at = resp.GetRetryAt().AsTime().Local()
							said = "Retry scheduled for " + at.Format("Jan 2 15:04")
						case "retried":
							said = "Retrying the last message"
						case "cancelled":
							said = "Scheduled retry canceled"
						default:
							said = "Limit reset time is unknown"
							if cancel {
								said = "No retry scheduled"
							}
						}
						update(func(d *sessionSettingsData) { d.RetryAt = at })
						return said, nil
					})
				}
			}
			retryDesc := "Send the last message again"
			if !data.RetryAt.IsZero() {
				retryDesc = "Scheduled for " + data.RetryAt.Format("Jan 2 15:04")
			} else if sess.Transcript != nil && sess.Transcript.Exhausted().GetWords() != "" {
				retryDesc = sess.Transcript.Exhausted().GetWords()
			}
			rows = append(rows, kit.SettingRow(t, "Retry", "", retryDesc, kit.SplitButton(kit.SplitButtonProps{
				ID:        "sessset-retry",
				Label:     "Retry now",
				OnDefault: wait(true, false),
				Options: []kit.SplitOption{
					{ID: "now", Label: "Retry now", Run: wait(true, false)},
					{ID: "reset", Label: "Retry after limit reset", Run: wait(false, false)},
					{ID: "cancel", Label: "Cancel scheduled retry", Run: wait(false, true)},
				},
			}), false))
		}
		out = append(out, sessionRows(t, "", rows...))
	}

	// Fallback models
	check := func(live bool) func() {
		return func() {
			svcs := p.Runtime.Services()
			if data.FallbackBusy || svcs == nil || svcs.Agent == nil {
				return
			}
			update(func(d *sessionSettingsData) { d.FallbackBusy = true })
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
				defer cancel()
				resp, err := svcs.Agent.CheckFallbacks(bg, &agentv1.CheckFallbacksRequest{Live: live, RequestId: rand.Text()})
				update(func(d *sessionSettingsData) {
					d.FallbackBusy = false
					if err == nil {
						d.Fallbacks = resp
					}
				})
				if err != nil {
					report("", err)
				}
			}()
		}
	}
	desc := "Used when the session model fails"
	fb := data.Fallbacks
	if fb != nil && len(fb.GetResults()) == 0 && len(fb.GetDropped()) == 0 {
		desc = "No fallback models configured"
	}
	fbRows := []element.Node{kit.SettingRow(t, "Fallback models", "", desc, kit.SplitButton(kit.SplitButtonProps{
		ID:        "sessset-fallbacks",
		Label:     "Check",
		OnDefault: check(false),
		Options: []kit.SplitOption{
			{ID: "static", Label: "Check configuration", Run: check(false)},
			{ID: "live", Label: "Send test requests", Run: check(true)},
		},
	}), false)}
	if data.FallbackBusy {
		fbRows = append(fbRows, kit.LoadingRow(t, "Checking fallback models..."))
	} else {
		for _, r := range fb.GetResults() {
			dot := t.Danger
			if r.GetReady() {
				dot = t.Success
			}
			meta := r.GetStatus()
			if r.LatencyMs != nil {
				meta += fmt.Sprintf(" · %d ms", r.GetLatencyMs())
			}
			fbRows = append(fbRows, kit.DotListRow(t, dot, r.GetEntry(), meta, r.GetError()))
		}
		for _, d := range fb.GetDropped() {
			fbRows = append(fbRows, kit.StatusRow(t.Warning, t.FGSecondary, d))
		}
	}
	if len(out) > 0 {
		out = append(out, kit.Hairline(t, 1))
	}
	return append(out, sessionRows(t, "", fbRows...))
}

// renderSessionInfoSection renders where the session works, its activity, and the server environment.
func renderSessionInfoSection(
	t style.Theme,
	curApp *app.App,
	p SessionSettingsDialogProps,
	sid string,
	data sessionSettingsData,
	update func(func(*sessionSettingsData)),
	change func(sessionChange),
	report func(string, error),
	span string,
	setSpan func(string),
) []element.Node {
	var out []element.Node

	if wd := data.Workdir; sid != "" && wd != nil {
		move := func(heal, follow bool) func() {
			return func() {
				change(func(ctx context.Context, svcs *rt.Services, id string) (string, error) {
					resp, err := svcs.Agent.Workdir(ctx, &agentv1.WorkdirRequest{SessionId: id, Heal: heal, Follow: follow})
					if err == nil && !resp.GetMoved() {
						return "Working directory unchanged", nil
					}
					return resp.GetSaid(), err
				})
			}
		}
		dot := t.Success
		var right []element.Node
		if !wd.GetExists() {
			dot = t.Danger
			right = append(right, kit.SecondaryBtn("sessset-dir-repair", "Repair", style.Primary, move(true, false)))
		}
		shell := wd.GetShellDirectory()
		if shell != "" && shell != wd.GetDirectory() && shell != wd.GetTerminalDirectory() {
			right = append(right, kit.SecondaryBtn("sessset-dir-follow", "Use shell directory", style.ToneAuto, move(false, true)))
		} else {
			shell = ""
		}
		meta := wd.GetBackend()
		if meta == "" {
			meta = wd.GetPlace()
		}
		rows := []element.Node{kit.DotListRow(t, dot, "Working directory", meta, wd.GetSaid(), right...)}
		if shell != "" {
			rows = append(rows, kit.ListRow(t, "Shell directory", "", shell))
		}
		for _, w := range data.Worktrees {
			title := w.GetBranch()
			if title == "" {
				title = "Worktree"
			}
			wm := "worktree"
			if w.GetGoal() != "" {
				wm = "subagent · " + w.GetGoal()
			} else if w.GetSubagentId() != "" {
				wm = "subagent"
			}
			rows = append(rows, kit.ListRow(t, title, wm, w.GetPath()))
		}
		out = append(out, sessionRows(t, "Location", rows...))
	}

	if sid != "" {
		shortID := middleEllipsis(sid, 28)
		idTip := ""
		if shortID != sid {
			idTip = sid
		}
		idRow := component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
			component.Text("Session ID", style.Style{FG: t.FGSecondary, Width: style.Cells(12), TextWrap: style.WrapNone, FlexShrink: style.Off}),
			component.Box(component.Props{Tooltip: idTip, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				component.Text(shortID, style.Style{FG: t.FG, TextWrap: style.WrapTruncate}),
			),
			kit.PlainBtn("sessset-copy-id", "Copy", t.Primary, true, func() {
				if curApp != nil {
					if err := curApp.Clipboard().Write(sid); err != nil {
						report("Copied (in-app clipboard only)", nil)
					} else {
						report("Copied session ID", nil)
					}
				}
			}),
		)
		var lines []element.Node
		lines = append(lines, idRow)
		for _, line := range data.Visit.GetLines() {
			label, val, ok := strings.Cut(line, ": ")
			if !ok {
				label, val = "", line
			}
			// Avoid 3-line wrapping of raw 70-char session IDs in narrow terminals; Session ID is already shown above with Copy.
			if strings.EqualFold(strings.TrimSpace(label), "session") && strings.TrimSpace(val) == sid {
				continue
			}
			displayVal := val
			valTip := ""
			if len(val) > 40 && !strings.Contains(val, " ") {
				displayVal = middleEllipsis(val, 32)
				if displayVal != val {
					valTip = val
				}
			}
			lines = append(lines, component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
				component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(12), TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Box(component.Props{Tooltip: valTip, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					component.Text(displayVal, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
				),
			))
		}
		if len(lines) == 1 {
			if !data.VisitLoaded {
				lines = append(lines, component.Text("Loading activity...", style.Style{FG: t.FGSecondary}))
			} else {
				lines = append(lines, component.Text("No activity recorded in this window.", style.Style{FG: t.FGSecondary}))
			}
		}
		if len(out) > 0 {
			out = append(out, kit.Hairline(t, 1))
		}
		out = append(out, sessionRows(t, "Activity",
			kit.SegmentedBar("sessset-span", []kit.SegmentOption{
				{Label: "Whole session", Value: "all"},
				{Label: "Last 24 hours", Value: "day"},
				{Label: "Last hour", Value: "hour"},
			}, span, setSpan),
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...),
		))
	}

	reloadEnv := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Agent == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Agent.ReloadEnv(bg, &agentv1.ReloadEnvRequest{SessionId: sid, RequestId: rand.Text()})
			if err != nil {
				report("", err)
				return
			}
			update(func(d *sessionSettingsData) { d.Env = resp })
		}()
	}
	envMeta, envDesc := "", "Reads the profile's .env file again"
	if data.Env != nil {
		envMeta = fmt.Sprintf("%d variables · %d changed", len(data.Env.GetNames()), data.Env.GetUpdated())
		envDesc = data.Env.GetPath() + " · " + strings.Join(data.Env.GetNames(), ", ")
		if len(data.Env.GetNames()) == 0 {
			envDesc = strings.ReplaceAll(data.Env.GetSaid(), "`", "")
		}
	}
	rows := []element.Node{kit.ListRow(t, "Environment file", envMeta, envDesc, kit.SecondaryBtn("sessset-env-reload", "Reload", style.ToneAuto, reloadEnv))}

	if b := data.Battery; b != nil {
		dot, meta, desc := t.FGDisabled, "", "No battery detected"
		if b.GetAvailable() {
			switch b.GetCategory() {
			case "good":
				dot = t.Success
			case "warn":
				dot = t.Warning
			case "bad", "critical":
				dot = t.Danger
			}
			meta = fmt.Sprintf("%d%%", b.GetPercent())
			switch {
			case b.GetCharging():
				desc = "Charging"
			case b.GetPlugged():
				desc = "Plugged in"
			default:
				desc = "On battery"
				if left := kit.FormatDurationShort(time.Duration(b.GetSecondsLeft()) * time.Second); left != "" {
					desc += " · " + left + " left"
				}
			}
			if b.GetSaver() {
				desc += " · power saving"
			}
		}
		rows = append(rows, kit.DotListRow(t, dot, "Server battery", meta, desc))
	}
	if len(out) > 0 {
		out = append(out, kit.Hairline(t, 1))
	}
	return append(out, sessionRows(t, "Server", rows...))
}

func middleEllipsis(s string, maxRunes int) string {
	r := []rune(s)
	if maxRunes < 7 || len(r) <= maxRunes {
		return s
	}
	head := (maxRunes - 1) / 2
	tail := maxRunes - 1 - head
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}
