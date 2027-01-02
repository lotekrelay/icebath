package prompts

import (
	"cmp"
	"context"
	"crypto/rand"
	"maps"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type connectionProps struct {
	Theme   style.Theme
	Compact bool
	Op      *mcpv1.Operation
	Pager   element.Node
	H       Handlers
	Btn     func(id, label string, tone style.Tone, solid bool, fn func()) element.Node
	BtnGap  style.Dimension
}

// connectionSignIns holds which sign-ins wait for a pasted redirect URL, by sign-in ID.
type connectionSignIns struct {
	Rev     uint64
	Asking  map[string]bool
	Refused map[string]string
}

type connectionFlow struct {
	stop  func()
	paste chan string
}

// connectionPrompt renders an MCP connection request: one row per target, with the full text and inputs of a row in a dialog.
var connectionPrompt = component.New(func(c *state.Ctx, p connectionProps) element.Node {
	t, op := p.Theme, p.Op
	curApp := state.Use(c, app.Current)
	signIns := state.UseRef(c, state.NewStore(connectionSignIns{})).Current
	signSnap := state.Use(c, signIns)
	flows := state.UseRef(c, map[string]*connectionFlow{}).Current
	openRow, setOpenRow := state.UseState(c, "")
	values, setValues := state.UseState(c, map[string]string{})
	paste, setPaste := state.UseState(c, "")
	said, setSaid := state.UseState(c, "")
	formErr, setFormErr := state.UseState(c, "")
	copied, setCopied := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)
	tick, setTick := state.UseState(c, 0)

	var tickDur time.Duration
	if op.GetDeadline() != nil {
		tickDur = time.Second
	}
	state.UseInterval(c, tickDur, func() { setTick(tick + 1) })

	// Follow every open sign-in so its browser redirect is caught, or can be pasted.
	var ids []string
	for _, tgt := range op.GetTargets() {
		if tgt.GetSignin() != "" && tgt.GetConnectUrl() != "" && !tgt.GetResolved() {
			ids = append(ids, tgt.GetSignin())
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		live := map[string]bool{}
		for _, id := range ids {
			live[id] = true
		}
		for id, flow := range flows {
			if !live[id] {
				flow.stop()
				delete(flows, id)
			}
		}
		for _, tgt := range op.GetTargets() {
			id := tgt.GetSignin()
			if !live[id] || flows[id] != nil || p.H.OnFollowSignIn == nil {
				continue
			}
			ch := make(chan string, 1)
			ask := func(asking bool, refused string) {
				signIns.Update(func(s connectionSignIns) connectionSignIns {
					next := connectionSignIns{Rev: s.Rev + 1, Asking: map[string]bool{}, Refused: map[string]string{}}
					maps.Copy(next.Asking, s.Asking)
					maps.Copy(next.Refused, s.Refused)
					next.Asking[id], next.Refused[id] = asking, refused
					return next
				})
			}
			stop := p.H.OnFollowSignIn(&signinv1.Step{
				Id: id, Link: tgt.GetConnectUrl(), Redirect: tgt.GetRedirect(), Relay: tgt.GetRelay(),
			}, icebath.SignInOptions{
				Paste: func(ctx context.Context, q icebath.SignInPaste) (string, error) {
					ask(true, q.Refused)
					defer ask(false, "")
					select {
					case link := <-ch:
						return link, nil
					case <-ctx.Done():
						return "", ctx.Err()
					}
				},
			})
			flows[id] = &connectionFlow{stop: stop, paste: ch}
		}
		return nil
	}, state.On(strings.Join(ids, "\n")))
	state.UseEffect(c, func() state.Cleanup {
		return func() {
			for id, flow := range flows {
				flow.stop()
				delete(flows, id)
			}
		}
	}, state.OnMount)

	showRow := func(name string) {
		setValues(map[string]string{})
		setPaste("")
		setFormErr("")
		setCopied(false)
		setOpenRow(name)
	}
	respond := func(req *mcpv1.RespondRequest) {
		if busy || p.H.OnRespondMCP == nil {
			return
		}
		req.Id, req.Session, req.RequestId = op.GetId(), op.GetSession(), rand.Text()
		setBusy(true)
		p.H.OnRespondMCP(req, func() {
			setValues(map[string]string{})
			setSaid("")
			setBusy(false)
		})
	}
	skip := func(tgt *mcpv1.Target) {
		respond(&mcpv1.RespondRequest{Answers: []*mcpv1.TargetAnswer{{Name: tgt.GetName(), Status: "skipped"}}})
		showRow("")
	}
	approve := func(tgt *mcpv1.Target) {
		env := map[string]string{}
		for _, spec := range tgt.GetRequired() {
			val := cmp.Or(strings.TrimSpace(values[spec.GetName()]), spec.GetDefault())
			if val == "" && spec.GetRequired() {
				setFormErr("Enter " + safetext.Reveal(spec.GetName()))
				return
			}
			if val != "" {
				env[spec.GetName()] = val
			}
		}
		setFormErr("")
		respond(&mcpv1.RespondRequest{Answers: []*mcpv1.TargetAnswer{{Name: tgt.GetName(), Status: "approved", Env: env}}})
	}

	meta := ""
	if dl := op.GetDeadline(); dl != nil {
		if rem := time.Until(dl.AsTime()); rem > 0 {
			meta = "Times out in " + formatCountdown(rem)
		}
	}
	head := component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
		component.Text("MCP connections · "+connectionActionLabel(op.GetAction()), style.Style{FG: t.Primary, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
		component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
			kit.TextOrNil(meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			p.Pager,
		),
	)
	maxRows, rowGap, maxDesc := style.Cells(12), style.Cells(0), 100
	if p.Compact {
		maxRows, rowGap, maxDesc = style.Cells(5), style.Cells(1), 44
	}
	resume := p.Btn("mcp-continue", "Continue", style.Neutral, false, func() { respond(&mcpv1.RespondRequest{Settle: true}) })

	if len(op.GetTargets()) == 0 {
		suggested := op.GetDisplay().GetSuggested()
		var suggestNode element.Node
		if len(suggested) > 0 {
			var btns []element.Node
			for _, raw := range suggested {
				srvName := raw
				lbl := safetext.Reveal(srvName)
				if strings.TrimSpace(lbl) == "" {
					continue
				}
				btns = append(btns, p.Btn("mcp-suggest-"+srvName, "Connect "+lbl, style.Neutral, false, func() {
					respond(&mcpv1.RespondRequest{Said: "Connect " + srvName})
				}))
			}
			suggestNode = component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Suggested servers:", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Row(component.Props{Width: style.Full, Gap: p.BtnGap, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, btns...),
			)
		} else {
			suggestNode = component.Text("No servers suggested.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord, FlexShrink: style.Off})
		}
		send := func(val string) {
			if val = strings.TrimSpace(val); val != "" {
				respond(&mcpv1.RespondRequest{Said: val})
			}
		}
		return kit.TintPanel(t, style.Primary, 2, 0,
			component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				head,
				suggestNode,
			),
			kit.AutoTextArea(kit.AutoTextAreaProps{
				ID:            "mcp-said",
				Value:         state.Bind(said, setSaid),
				Placeholder:   "Type which server to connect...",
				MinRows:       1,
				MaxRows:       4,
				SubmitOnEnter: true,
				OnSubmit:      send,
			}),
			component.Row(component.Props{Gap: p.BtnGap, AlignItems: style.Center},
				p.Btn("mcp-said-submit", "Submit", style.Primary, true, func() { send(said) }),
				resume,
			),
		)
	}

	var rows []element.Node
	var shown *mcpv1.Target
	for _, target := range op.GetTargets() {
		tgt := target
		name := tgt.GetName()
		if name == openRow {
			shown = tgt
		}
		desc := connectionSummary(tgt)
		// Only a row whose text fits in the dock is approved there.
		whole := text.Width(name) <= 30 && text.Width(desc) <= maxDesc && !strings.Contains(desc, "\n")
		wrap := style.WrapWord
		if !whole {
			wrap = style.WrapTruncate
			desc = strings.Join(strings.Fields(desc), " ")
		}
		var acts []element.Node
		switch {
		case !tgt.GetResolved() && tgt.GetConnectUrl() != "":
			acts = append(acts, p.Btn("mcp-details-"+name, "Sign in", style.Primary, true, func() { showRow(name) }))
		case connectionApprovable(tgt) && len(tgt.GetRequired()) > 0:
			acts = append(acts, p.Btn("mcp-details-"+name, "Set up", style.Primary, true, func() { showRow(name) }))
		case !whole:
			acts = append(acts, p.Btn("mcp-details-"+name, "Details", style.Primary, connectionApprovable(tgt), func() { showRow(name) }))
		case connectionApprovable(tgt):
			acts = append(acts, p.Btn("mcp-approve-"+name, connectionApproveLabel(tgt), style.Primary, true, func() { approve(tgt) }))
		}
		if !tgt.GetResolved() {
			acts = append(acts, p.Btn("mcp-skip-"+name, "Skip", style.Neutral, false, func() { skip(tgt) }))
		}
		rows = append(rows, component.Row(component.Props{Key: name, Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
			component.Row(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0, AlignItems: style.Start},
				component.Text("● ", style.Style{FG: connectionColor(t, tgt), Width: style.Cells(2), TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0},
					component.Text(safetext.Reveal(name), style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
					component.Text(connectionKind(tgt)+" · "+connectionState(tgt), style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate}),
					kit.TextOrNil(desc, style.Style{FG: t.FGDisabled, TextWrap: wrap}),
				),
			),
			component.Row(component.Props{Gap: p.BtnGap, AlignItems: style.Center, FlexShrink: style.Off}, acts...),
		))
	}
	list := component.ScrollView(component.ScrollViewProps{Props: component.Props{ID: "mcp-targets", Width: style.Full, MaxHeight: maxRows, FlexShrink: style.Off}},
		component.Col(component.Props{Width: style.Full, Gap: rowGap, FlexShrink: style.Off}, rows...),
	)
	actions := component.Row(component.Props{Gap: p.BtnGap, AlignItems: style.Center}, resume)

	var dialog element.Node
	if shown != nil {
		tgt := shown
		id := tgt.GetSignin()
		sendPaste := func() {
			if flow := flows[id]; flow != nil && strings.TrimSpace(paste) != "" {
				select {
				case flow.paste <- strings.TrimSpace(paste):
					setPaste("")
				default:
				}
			}
		}
		body := connectionDetails(t, tgt)
		if link := tgt.GetConnectUrl(); link != "" && !tgt.GetResolved() {
			if len(body) > 0 && !p.Compact {
				body = append(body, kit.Hairline(t, 1))
			}
			copyLabel := "Copy link"
			if copied {
				copyLabel = "Copied"
			}
			var linkNode element.Node = component.Text(safetext.Reveal(link), style.Style{FG: t.Primary, TextWrap: style.WrapChar, FlexShrink: style.Off})
			if p.Compact {
				linkNode = component.ScrollView(component.ScrollViewProps{
					Props: component.Props{Width: style.Full, MaxHeight: style.Cells(3), FlexShrink: style.Off},
				}, linkNode)
			}
			body = append(body,
				linkNode,
				component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
					kit.PrimaryBtn("mcp-target-open", "Open link", style.Primary, func() {
						if p.H.OnOpenLink != nil {
							p.H.OnOpenLink(link)
						}
					}),
					kit.SecondaryBtn("mcp-target-copy", copyLabel, style.ToneAuto, func() {
						if curApp != nil {
							_ = curApp.Clipboard().Write(link)
							setCopied(true)
						}
					}),
				),
			)
			if signSnap.Asking[id] {
				if !p.Compact {
					body = append(body, kit.Hairline(t, 1))
				}
				if refused := signSnap.Refused[id]; refused != "" {
					body = append(body, component.Text(safetext.Reveal(refused), style.Style{FG: t.Danger, TextWrap: style.WrapWord, FlexShrink: style.Off}))
				}
				body = append(body, connectionInput("mcp-target-paste", "Redirect URL (if browser sign-in did not finish)", "http://127.0.0.1:...", state.Bind(paste, setPaste), 0, t, sendPaste))
			}
		}
		if connectionApprovable(tgt) && len(tgt.GetRequired()) > 0 {
			if len(body) > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			for _, s := range tgt.GetRequired() {
				spec := s
				label := safetext.Reveal(cmp.Or(spec.GetPrompt(), spec.GetName()))
				placeholder := safetext.Reveal(spec.GetName())
				var mask rune
				if spec.GetSecret() {
					mask = '•'
				}
				if spec.GetDefault() != "" {
					placeholder = "Default"
					if !spec.GetSecret() {
						label += "\nDefault: " + safetext.Reveal(spec.GetDefault())
					}
				} else if !spec.GetRequired() {
					placeholder = "Optional"
				}
				body = append(body, connectionInput("mcp-target-value-"+spec.GetName(), label, placeholder, state.Bind(values[spec.GetName()], func(v string) {
					next := maps.Clone(values)
					next[spec.GetName()] = v
					setValues(next)
				}), mask, t, func() { approve(tgt) }))
			}
		}
		if formErr != "" {
			body = append(body, component.Text(formErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord, FlexShrink: style.Off}))
		}
		if tgt.GetState() == "initiated" && tgt.GetConnectUrl() == "" {
			body = append(body, kit.LoadingRow(t, "Connecting..."))
		}

		var acts []element.Node
		if tgt.GetResolved() {
			acts = append(acts, kit.PrimaryBtn("mcp-target-done", "Done", style.Primary, func() { showRow("") }))
		} else {
			acts = append(acts, kit.SecondaryBtn("mcp-target-skip", "Skip", style.ToneAuto, func() { skip(tgt) }))
			if id != "" && tgt.GetConnectUrl() != "" {
				acts = append(acts, kit.SecondaryBtn("mcp-target-cancel", "Cancel sign-in", style.ToneAuto, func() {
					if p.H.OnCancelSignIn != nil {
						p.H.OnCancelSignIn(id)
					}
				}))
			}
			if signSnap.Asking[id] {
				acts = append(acts, kit.PrimaryBtn("mcp-target-paste-submit", "Submit", style.Primary, sendPaste))
			}
			if connectionApprovable(tgt) {
				acts = append(acts, kit.PrimaryBtn("mcp-target-approve", connectionApproveLabel(tgt), style.Primary, func() { approve(tgt) }))
			}
		}
		bodyGap := style.Cells(1)
		if p.Compact {
			bodyGap = style.Zero
		}
		dialog = kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "mcp-target-dialog",
			Title:    "Connection · " + safetext.Reveal(tgt.GetName()),
			MaxWidth: 72,
			OnClose:  func() { showRow("") },
			Actions:  acts,
		}, component.Col(component.Props{Width: style.Full, Gap: bodyGap, FlexShrink: style.Off}, body...))
	}

	if p.Compact {
		return kit.TintPanel(t, style.Primary, 2, 1, head, list, actions, dialog)
	}
	return kit.TintPanel(t, style.Primary, 2, 0,
		component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, head, list),
		actions,
		dialog,
	)
})

// connectionDetails renders everything the server says about a target, unshortened.
func connectionDetails(t style.Theme, tgt *mcpv1.Target) []element.Node {
	var fields []element.Node
	field := func(label, val string, wrap style.TextWrap) {
		if val == "" {
			return
		}
		fields = append(fields, component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(19), TextWrap: style.WrapNone, FlexShrink: style.Off}),
			component.Text(safetext.Reveal(val), style.Style{FG: t.FGHighlight, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: wrap}),
		))
	}
	if text.Width(tgt.GetName()) > 30 {
		field("Name", tgt.GetName(), style.WrapChar)
	}
	field("Status", connectionKind(tgt)+" · "+connectionState(tgt), style.WrapWord)
	field("Step", tgt.GetPhase(), style.WrapWord)
	launch := tgt.GetLaunch()
	if launch.GetKind() == "remote" {
		field("Endpoint", launch.GetTarget(), style.WrapChar)
	} else {
		field("Command", launch.GetTarget(), style.WrapChar)
	}
	field("Working directory", launch.GetCwd(), style.WrapChar)
	field("Environment", strings.Join(launch.GetEnv(), ", "), style.WrapWord)
	field("Tools", strings.Join(tgt.GetTools(), ", "), style.WrapWord)

	body := []element.Node{component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, fields...)}
	detail := t.FG
	if tgt.GetState() == "failed" {
		detail = t.Danger
	}
	var notes []element.Node
	for _, s := range []struct {
		text string
		fg   style.Color
	}{{tgt.GetDetail(), detail}, {tgt.GetDiscoveryError(), t.Danger}, {tgt.GetInstructions(), t.FG}} {
		if strings.TrimSpace(s.text) != "" {
			notes = append(notes, component.Text(safetext.Reveal(strings.TrimSpace(s.text)), style.Style{FG: s.fg, TextWrap: style.WrapWord, FlexShrink: style.Off}))
		}
	}
	if len(notes) > 0 {
		if len(fields) > 0 {
			body = append(body, kit.Hairline(t, 1))
		}
		body = append(body, notes...)
	}
	return body
}

func connectionInput(id, label, placeholder string, value state.Prop[string], mask rune, t style.Theme, submit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord, FlexShrink: style.Off}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: id, Width: style.Full, Height: style.Cells(3), FlexShrink: style.Off, Material: style.Panel, Elevation: style.Flat},
					Value: value,
				},
				Placeholder: placeholder,
				OnSubmit:    func(string) { submit() },
			},
			Mask: mask,
		}),
	)
}

func connectionActionLabel(action string) string {
	raw := strings.TrimSpace(action)
	switch strings.ToLower(raw) {
	case "", "display":
		return "Suggested connections"
	case "connect", "enable", "install", "approve":
		return "MCP connection"
	case "authorize", "signin", "sign_in":
		return "MCP sign-in"
	case "disconnect", "disable", "remove":
		return "Disconnect server"
	default:
		clean := strings.ReplaceAll(safetext.Reveal(raw), "_", " ")
		if clean == "" {
			return "MCP connection"
		}
		return strings.ToUpper(clean[:1]) + clean[1:]
	}
}

// connectionSummary is the dock's text for a target: what it runs or contacts and what the server says about it.
func connectionSummary(tgt *mcpv1.Target) string {
	var parts []string
	add := func(prefix, val string) {
		if val = strings.TrimSpace(val); val != "" {
			parts = append(parts, prefix+safetext.Reveal(val))
		}
	}
	if launch := tgt.GetLaunch(); !tgt.GetResolved() {
		if launch.GetKind() == "remote" {
			add("Endpoint ", launch.GetTarget())
		} else {
			add("Command ", launch.GetTarget())
		}
		add("Working directory ", launch.GetCwd())
		add("Environment ", strings.Join(launch.GetEnv(), ", "))
	}
	add("", tgt.GetPhase())
	add("", tgt.GetDetail())
	add("", tgt.GetDiscoveryError())
	if n := len(tgt.GetTools()); n > 0 {
		add("", kit.Plural(n, "tool", "tools"))
	}
	if !tgt.GetResolved() {
		add("", tgt.GetInstructions())
	}
	return strings.Join(parts, " · ")
}

// connectionApprovable reports whether approving the target starts anything. A pending sign-in waits for its link instead.
func connectionApprovable(tgt *mcpv1.Target) bool {
	if tgt.GetResolved() || tgt.GetConnectUrl() != "" {
		return false
	}
	return tgt.GetState() == "failed" || (tgt.GetState() == "pending" && tgt.GetAction() != "authorize")
}

func connectionApproveLabel(tgt *mcpv1.Target) string {
	if tgt.GetState() == "failed" {
		return "Retry"
	}
	return "Approve"
}

func connectionKind(tgt *mcpv1.Target) string {
	switch tgt.GetKind() {
	case "", "mcp":
		return "MCP server"
	}
	return safetext.Reveal(tgt.GetKind())
}

func connectionState(tgt *mcpv1.Target) string {
	switch tgt.GetState() {
	case "initiated":
		if tgt.GetConnectUrl() != "" {
			return "waiting for sign-in"
		}
		return "connecting"
	case "not_connected":
		return "not connected"
	}
	return safetext.Reveal(tgt.GetState())
}

func connectionColor(t style.Theme, tgt *mcpv1.Target) style.Color {
	switch tgt.GetState() {
	case "connected":
		return t.Success
	case "skipped", "not_connected":
		return t.FGDisabled
	case "failed":
		return t.Danger
	}
	return t.Warning
}
