package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	nemorelayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1"
	relayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type relayModelsProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
	OnClose  func()
}

// relayModelsDialog lists the provider/model IDs relay clients can request.
var relayModelsDialog = component.New(func(c *state.Ctx, p relayModelsProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	resp, setResp := state.UseState[*relayv1.ModelsResponse](c, nil)
	errText, setErrText := state.UseState(c, "")
	filter, setFilter := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Relay == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 45*time.Second)
		go func() {
			defer cancel()
			got, err := svcs.Relay.Models(bg, &relayv1.ModelsRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime))

	var body []element.Node
	sub := "Model IDs available to relay clients"
	switch {
	case errText != "":
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	case resp == nil:
		body = append(body, kit.LoadingRow(t, "Loading models..."))
	case len(resp.GetModels()) == 0:
		body = append(body, component.Text("No models available. Connect a provider first.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	default:
		if len(resp.GetModels()) > 8 {
			body = append(body,
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "relay-model-filter", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(filter, setFilter),
						},
						Placeholder: "Filter models",
					},
					Prefix: "⌕ ",
				}),
				kit.Hairline(t, 1),
			)
		}
		q := strings.ToLower(strings.TrimSpace(filter))
		var rows []element.Node
		matched := 0
		shownCount := 0
		for _, id := range resp.GetModels() {
			if q != "" && !strings.Contains(strings.ToLower(id), q) {
				continue
			}
			matched++
			if shownCount >= maxModelRows {
				continue
			}
			if shownCount > 0 {
				rows = append(rows, kit.Hairline(t, 1))
			}
			shownCount++
			rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 2, JustifyContent: style.SpaceBetween, FlexShrink: style.Off},
				component.Text(id, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapChar}),
				kit.PlainBtn("relay-model-copy-"+id, "Copy", t.Primary, true, func() {
					intgCopyNotice(curApp, id, "Model ID copied", p.OnNotice)
				}),
			))
		}
		if shownCount == 0 {
			body = append(body, component.Text("No matching models", style.Style{FG: t.FGSecondary}))
		} else {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...))
		}
		if matched > shownCount {
			body = append(body, component.Text(fmt.Sprintf("%d more, use the filter to narrow the list", matched-shownCount), style.Style{FG: t.FGSecondary}))
		}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "relay-models-modal",
		Title:    "Relay models",
		Subtitle: sub,
		MaxWidth: 72,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.PrimaryBtn("relay-models-done", "Done", style.Primary, p.OnClose)},
	}, body...)
})

type relayClientEditProps struct {
	Runtime   *rt.Runtime
	Client    *relayv1.Client
	Providers []*relayv1.Provider
	OnNotice  func(string)
	OnClose   func()
}

// relayClientEditDialog changes the rate limit and allowed providers of a relay client.
var relayClientEditDialog = component.New(func(c *state.Ctx, p relayClientEditProps) element.Node {
	t := state.Use(c, app.Theme)
	limit, setLimit := state.UseState(c, strconv.Itoa(int(p.Client.GetLimit())))
	scope := "all"
	if len(p.Client.GetProviders()) > 0 {
		scope = "selected"
	}
	access, setAccess := state.UseState(c, scope)
	chosen, setChosen := state.UseState(c, slices.Clone(p.Client.GetProviders()))
	errText, setErrText := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)

	submit := func() {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Relay == nil {
			return
		}
		n := 0
		if raw := strings.TrimSpace(limit); raw != "" {
			var err error
			if n, err = strconv.Atoi(raw); err != nil || n < 0 || n > 1<<30 {
				setErrText("Enter a whole number for the limit.")
				return
			}
		}
		var allowed []string
		if access == "selected" {
			for _, pv := range p.Providers {
				if slices.Contains(chosen, pv.GetName()) {
					allowed = append(allowed, pv.GetName())
				}
			}
			// An empty list allows every provider.
			if len(allowed) == 0 {
				setErrText("Select at least one provider.")
				return
			}
		}
		lim := int32(n)
		setBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Relay.UpdateClient(bg, &relayv1.UpdateClientRequest{
				Name:             p.Client.GetName(),
				Limit:            &lim,
				ReplaceProviders: true,
				Providers:        allowed,
			})
			setBusy(false)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			p.OnClose()
			if p.OnNotice != nil {
				p.OnNotice("Updated relay client " + resp.GetClient().GetName())
			}
		}()
	}

	var body []element.Node
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	body = append(body,
		component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text("Requests per minute limit (0 = unlimited)", style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "relay-edit-limit", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
						Value: state.Bind(limit, setLimit),
					},
					Placeholder: "0",
					OnSubmit:    func(string) { submit() },
				},
			}),
		),
		component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text("Providers", style.Style{FG: t.FGSecondary}),
			kit.SegmentedBar("relay-edit-access", []kit.SegmentOption{
				{ID: "relay-edit-all", Label: "All", Value: "all"},
				{ID: "relay-edit-selected", Label: "Selected", Value: "selected"},
			}, access, setAccess),
		),
	)
	if access == "selected" {
		var boxes []element.Node
		for _, pvItem := range p.Providers {
			pv := pvItem
			lbl := pv.GetTitle()
			if lbl == "" {
				lbl = pv.GetName()
			}
			if !pv.GetOffered() {
				lbl += " (disabled in relay settings)"
			}
			boxes = append(boxes, component.Checkbox(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "relay-edit-prov-" + pv.GetName(), Label: lbl},
					Value: state.Bind(slices.Contains(chosen, pv.GetName()), func(on bool) {
						next := slices.DeleteFunc(slices.Clone(chosen), func(n string) bool { return n == pv.GetName() })
						if on {
							next = append(next, pv.GetName())
						}
						setChosen(next)
						setErrText("")
					}),
				},
			}))
		}
		if len(boxes) == 0 {
			boxes = append(boxes, component.Text("No providers configured", style.Style{FG: t.FGSecondary}))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, boxes...))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "relay-edit-modal",
		Title:    "Edit " + p.Client.GetName(),
		Subtitle: "Rate limit and provider access for this client",
		MaxWidth: 60,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("relay-edit-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("relay-edit-submit", "Save", style.Primary, submit),
		},
	}, body...)
})

type nemoPluginsProps struct {
	Runtime *rt.Runtime
	OnClose func()
}

// nemoPluginsDialog edits the NeMo relay plugins file with server-side validation.
var nemoPluginsDialog = component.New(func(c *state.Ctx, p nemoPluginsProps) element.Node {
	t := state.Use(c, app.Theme)
	resp, setResp := state.UseState[*nemorelayv1.PluginsResponse](c, nil)
	text, setText := state.UseState(c, "")
	readable, setReadable := state.UseState(c, false)
	errText, setErrText := state.UseState(c, "")
	busy, setBusy := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.NemoRelay == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
		go func() {
			defer cancel()
			got, err := svcs.NemoRelay.Plugins(bg, &nemorelayv1.ProfileRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setText(got.GetText())
			// A file that exists but could not be read must not be overwritten.
			setReadable(got.GetExists() || got.GetFailure() == "" || got.GetText() != "")
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime))

	save := func(check bool) {
		svcs := p.Runtime.Services()
		if busy != "" || !readable || svcs == nil || svcs.NemoRelay == nil {
			return
		}
		if check {
			setBusy("check")
		} else {
			setBusy("save")
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			got, err := svcs.NemoRelay.Save(bg, &nemorelayv1.SaveRequest{Text: text, Check: check})
			setBusy("")
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setResp(got)
		}()
	}

	var body, acts []element.Node
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if resp == nil && errText == "" {
		body = append(body, kit.LoadingRow(t, "Loading plugins file..."))
	}
	if resp != nil {
		if resp.GetFailure() != "" || len(resp.GetDiagnostics()) == 0 {
			dot := t.FGSecondary
			if resp.GetFailure() != "" {
				dot = t.Danger
			} else if resp.GetSaved() {
				dot = t.Success
			}
			if msg := intgCleanNemoMsg(resp.GetMessage()); msg != "" {
				body = append(body, kit.StatusRow(dot, t.FG, msg))
			}
		} else {
			for _, dg := range resp.GetDiagnostics() {
				dot := t.Warning
				if dg.GetLevel() == "error" {
					dot = t.Danger
				}
				msg := dg.GetMessage()
				if where := strings.Trim(dg.GetComponent()+"."+dg.GetField(), "."); where != "" {
					msg = where + ": " + msg
				}
				body = append(body, kit.StatusRow(dot, t.FG, msg))
			}
			if resp.GetSaved() {
				body = append(body, kit.StatusRow(t.Success, t.FG, "Plugins file saved"))
			}
		}
	}
	if resp != nil && readable {
		editorBG := kit.CodeEditorBG(t)
		locked := style.When{
			style.Hovered:      {BG: editorBG},
			style.Focused:      {BG: editorBG},
			style.FocusVisible: {BG: editorBG},
		}
		body = append(body, component.Box(component.Props{
			Width:   style.Full,
			BG:      editorBG,
			Padding: style.XY(1, 0),
			When:    locked,
		}, component.TextArea(component.TextAreaProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        "nemo-plugins-editor",
						Width:     style.Full,
						BG:        editorBG,
						Border:    style.Border{Frame: style.FrameNone},
						AutoFocus: true,
						When:      locked,
					},
					Value: state.Bind(text, setText),
				},
			},
			Lines:          component.Lines{LineNumbers: true},
			Rows:           12,
			MaxRows:        18,
			ActiveLine:     true,
			ExternalEditor: true,
		})))
		if len(resp.GetPlugins()) > 0 {
			var plugs []element.Node
			for _, pl := range resp.GetPlugins() {
				dot := t.FGDisabled
				if pl.GetFailure() != "" {
					dot = t.Danger
				} else if pl.GetOn() {
					dot = t.Success
				}
				name := pl.GetTitle()
				if name == "" {
					name = pl.GetName()
				}
				if pl.GetSaid() != "" {
					name += " · " + pl.GetSaid()
				}
				plugs = append(plugs, kit.StatusRow(dot, t.FG, name))
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, plugs...))
		}
		checkLbl, saveLbl := "Validate", "Save file"
		if busy == "check" {
			checkLbl = "Validating..."
		} else if busy == "save" {
			saveLbl = "Saving..."
		}
		acts = append(acts,
			kit.SecondaryBtn("nemo-plugins-check", checkLbl, style.ToneAuto, func() { save(true) }),
			kit.PrimaryBtn("nemo-plugins-save", saveLbl, style.Primary, func() { save(false) }),
		)
	}
	acts = append([]element.Node{kit.SecondaryBtn("nemo-plugins-close", "Close", style.ToneAuto, p.OnClose)}, acts...)
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "nemo-plugins-modal",
		Title:    "NeMo relay plugins",
		Subtitle: resp.GetFile(),
		MaxWidth: 88,
		OnClose:  p.OnClose,
		Actions:  acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

func intgNemoMarkDot(t style.Theme, st *nemorelayv1.Standing) style.Color {
	switch st.GetMark() {
	case statusv1.Mark_MARK_GOOD:
		return t.Success
	case statusv1.Mark_MARK_WARN:
		return t.Warning
	case statusv1.Mark_MARK_BAD:
		return t.Danger
	case statusv1.Mark_MARK_OFF:
		return t.FGDisabled
	}
	if st.GetOn() {
		return t.Primary
	}
	return t.FGDisabled
}

type intgNemoOffConsent struct {
	Plugin  string
	NextOff []string
	Message string
}

// intgNemoDetailCards renders NeMo Relay runtime status, restart action, activity counts,
// per-plugin toggles (nemo_relay.off), recent failures, events, and config paths.
func intgNemoDetailCards(
	t style.Theme,
	p IntegrationsViewProps,
	st *nemorelayv1.Standing,
	switchLines []string,
	onConsent func(*intgNemoOffConsent),
) []element.Node {
	if st == nil {
		return nil
	}
	svcs := p.Runtime.Services()
	var nodes []element.Node

	if len(switchLines) > 0 {
		var prog []element.Node
		prog = append(prog, kit.LoadingRow(t, "Updating NeMo Relay..."))
		for _, ln := range switchLines {
			prog = append(prog, component.Text(ln, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		nodes = append(nodes, kit.TintPanel(t, style.Primary, 2, 1, prog...))
	}

	// Runtime details card (only shown when enabled, installed, or reporting diagnostics)
	var detailRows []element.Node
	runtimeTitle := cmp.Or(strings.TrimSpace(st.GetHeadline()), "Runtime")
	var runtimeMeta []string
	if ph := strings.TrimSpace(st.GetPhaseSaid()); ph != "" {
		if strings.EqualFold(ph, runtimeTitle) {
			runtimeTitle = "Runtime"
		}
		runtimeMeta = append(runtimeMeta, ph)
	}
	if inst := strings.TrimSpace(st.GetInstalledSaid()); inst != "" {
		runtimeMeta = append(runtimeMeta, inst)
	}
	var verBits []string
	if v := strings.TrimSpace(st.GetRelay()); v != "" {
		verBits = append(verBits, "NeMo Relay "+v)
	}
	if py := strings.TrimSpace(st.GetPython()); py != "" {
		verBits = append(verBits, "Python "+py)
	}
	if st.GetPid() > 0 {
		verBits = append(verBits, fmt.Sprintf("pid %d", st.GetPid()))
	}
	if st.GetSessions() > 0 {
		verBits = append(verBits, kit.Plural(int(st.GetSessions()), "session", "sessions"))
	}
	if st.GetNextStart() != nil {
		verBits = append(verBits, "next start "+roomTime(st.GetNextStart()))
	}
	var runtimeActs []element.Node
	if st.GetRestartNeeded() && svcs != nil && svcs.Runner != nil {
		runtimeActs = append(runtimeActs, kit.PrimaryBtn("nemo-restart", "Restart runtime", style.Primary, func() {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
				defer cancel()
				resp, err := svcs.Runner.Control(bg, &runnerv1.ControlRequest{
					Name:      "nemo-relay",
					Unit:      "runtime",
					Verb:      "restart",
					RequestId: rand.Text(),
				})
				if p.OnNotice == nil {
					return
				}
				if err != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if ref := strings.TrimSpace(resp.GetRefusal()); ref != "" {
					p.OnNotice(ref)
				} else {
					p.OnNotice("Restarted NeMo Relay runtime")
				}
			}()
		}))
	}
	if logName := strings.TrimSpace(st.GetLog()); logName != "" && p.OnNavigate != nil {
		runtimeActs = append(runtimeActs, kit.SecondaryBtn("nemo-view-log", "View log", style.ToneAuto, func() {
			p.OnNavigate(nav.Route{View: nav.ViewConsole, Section: "logs", Target: "logs", Argument: logName})
		}))
	}
	if len(runtimeMeta) > 0 || len(verBits) > 0 || len(runtimeActs) > 0 || st.GetRestartSaid() != "" {
		desc := strings.Join(verBits, " · ")
		if rs := strings.TrimSpace(st.GetRestartSaid()); rs != "" {
			if desc != "" {
				desc += "\n" + rs
			} else {
				desc = rs
			}
		}
		detailRows = append(detailRows, kit.DotListRow(t, intgNemoMarkDot(t, st), runtimeTitle, strings.Join(runtimeMeta, " · "), desc, runtimeActs...))
	}
	if cnt := st.GetCounts(); cnt != nil && (cnt.GetStarts() > 0 || cnt.GetExits() > 0 || cnt.GetTools() > 0 || cnt.GetModels() > 0 || cnt.GetStreams() > 0 || cnt.GetRefusals() > 0 || cnt.GetFallbacks() > 0 || cnt.GetLost() > 0) {
		var procBits []string
		if cnt.GetStarts() > 0 {
			procBits = append(procBits, fmt.Sprintf("%d starts", cnt.GetStarts()))
		}
		if cnt.GetExits() > 0 {
			procBits = append(procBits, fmt.Sprintf("%d exits", cnt.GetExits()))
		}
		if cnt.GetStreams() > 0 {
			procBits = append(procBits, fmt.Sprintf("%d streams", cnt.GetStreams()))
		}
		if len(procBits) > 0 {
			detailRows = append(detailRows, kit.ListRow(t, "Process activity", "", strings.Join(procBits, " · ")))
		}
		var reqBits []string
		if cnt.GetTools() > 0 {
			reqBits = append(reqBits, fmt.Sprintf("%d tools", cnt.GetTools()))
		}
		if cnt.GetModels() > 0 {
			reqBits = append(reqBits, fmt.Sprintf("%d models", cnt.GetModels()))
		}
		if cnt.GetRefusals() > 0 {
			reqBits = append(reqBits, fmt.Sprintf("%d refusals", cnt.GetRefusals()))
		}
		if cnt.GetFallbacks() > 0 {
			reqBits = append(reqBits, fmt.Sprintf("%d fallbacks", cnt.GetFallbacks()))
		}
		if cnt.GetLost() > 0 {
			reqBits = append(reqBits, fmt.Sprintf("%d dropped", cnt.GetLost()))
		}
		if len(reqBits) > 0 {
			detailRows = append(detailRows, kit.ListRow(t, "Requests", "", strings.Join(reqBits, " · ")))
		}
	}
	if paths := st.GetConfigPaths(); len(paths) > 0 {
		detailRows = append(detailRows, kit.ListRow(t, "Config files", "", strings.Join(paths, "\n")))
	}
	if card := kit.GroupCard(t, "NeMo Relay status", "", nil, detailRows...); card != nil {
		nodes = append(nodes, card)
	}

	// Per-plugin enable/disable toggles (nemo_relay.off)
	if plugins := st.GetPlugins(); len(plugins) > 0 {
		curOff := []string{}
		seenOff := map[string]bool{}
		for _, pl := range plugins {
			for _, kb := range pl.GetKeptBy() {
				if !seenOff[kb] {
					seenOff[kb] = true
					curOff = append(curOff, kb)
				}
			}
		}
		saveOff := func(pluginName string, nextOff []string) {
			cli := p.Runtime.Client()
			if cli == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				_, err := cli.SaveSettings(bg, icebath.SettingsSave{
					Values: []icebath.SettingValue{{Key: "nemo_relay.off", Value: nextOff}},
				})
				if err != nil {
					desc := rt.DescribeError(err)
					if desc.NeedsConsent && onConsent != nil {
						onConsent(&intgNemoOffConsent{Plugin: pluginName, NextOff: nextOff, Message: desc.Message})
						return
					}
					if p.OnNotice != nil {
						p.OnNotice(desc.Message)
					}
				}
			}()
		}
		var plRows []element.Node
		for _, plItem := range plugins {
			pl := plItem
			plDot := t.FGDisabled
			switch {
			case pl.GetFailure() != "":
				plDot = t.Danger
			case pl.GetKeptOff():
				plDot = t.Warning
			case pl.GetOn():
				plDot = t.Success
			}
			plTitle := cmp.Or(pl.GetTitle(), pl.GetName())
			var right []element.Node
			if p.Runtime.Client() != nil && pl.GetName() != "" {
				isAllowed := !pl.GetKeptOff()
				right = append(right, component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "nemo-pl-toggle-" + pl.GetName(), Tooltip: "Allow or block plugin " + plTitle},
						Value: state.Bind(isAllowed, func(allow bool) {
							next := slices.Clone(curOff)
							if allow {
								removeSet := map[string]bool{pl.GetName(): true}
								for _, kb := range pl.GetKeptBy() {
									removeSet[kb] = true
								}
								next = slices.DeleteFunc(next, func(s string) bool { return removeSet[s] })
							} else if !slices.Contains(next, pl.GetName()) {
								next = append(next, pl.GetName())
							}
							saveOff(plTitle, next)
						}),
					},
				}))
			}
			plRows = append(plRows, kit.DotListRow(t, plDot, plTitle, pl.GetState(), pl.GetSaid(), right...))
		}
		if card := kit.GroupCard(t, "NeMo Relay plugins", kit.Plural(len(plRows), "plugin", "plugins"), nil, plRows...); card != nil {
			nodes = append(nodes, card)
		}
	}

	// Recent failures
	if fails := st.GetFailures(); len(fails) > 0 {
		var fRows []element.Node
		for i := len(fails) - 1; i >= 0 && len(fRows) < 10; i-- {
			fl := fails[i]
			when := ""
			if fl.GetAt() != nil {
				when = roomTime(fl.GetAt())
			}
			fRows = append(fRows, kit.DotListRow(t, t.Danger, fl.GetWhat(), when, ""))
		}
		if card := kit.GroupCard(t, "NeMo Relay failures", kit.Plural(len(fails), "failure", "failures"), nil, fRows...); card != nil {
			nodes = append(nodes, card)
		}
	}

	// Recent events & event counts
	if len(st.GetEventCounts()) > 0 || len(st.GetEvents()) > 0 {
		var eRows []element.Node
		if ec := st.GetEventCounts(); len(ec) > 0 {
			keys := make([]string, 0, len(ec))
			for k := range ec {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var parts []string
			for _, k := range keys {
				parts = append(parts, fmt.Sprintf("%s: %d", k, ec[k]))
			}
			eRows = append(eRows, kit.ListRow(t, "Event totals", "", strings.Join(parts, " · ")))
		}
		evs := st.GetEvents()
		for i := len(evs) - 1; i >= 0 && i >= len(evs)-8; i-- {
			ev := evs[i]
			title := ev.GetKind()
			if ev.GetName() != "" {
				title += " · " + ev.GetName()
			}
			meta := ev.GetCategory()
			if ev.GetAt() != "" {
				if meta != "" {
					meta += " · " + ev.GetAt()
				} else {
					meta = ev.GetAt()
				}
			}
			eRows = append(eRows, kit.ListRow(t, title, meta, ""))
		}
		if card := kit.GroupCard(t, "NeMo Relay events", kit.Plural(len(evs), "event", "events"), nil, eRows...); card != nil {
			nodes = append(nodes, card)
		}
	}

	return nodes
}

func intgCleanNemoMsg(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "Enable it with /nemorelay on.", "Turn on NeMo Relay to activate plugins.")
	s = strings.ReplaceAll(s, "Enable it with /nemorelay on", "Turn on NeMo Relay to activate plugins")
	return s
}
