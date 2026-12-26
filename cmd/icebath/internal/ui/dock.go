package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// dockProps are the data for drawing the prompts over the message field.
type dockProps struct {
	app   *core.App
	shown core.Shown
	// covered says a view or a dialog lies over the conversation
	covered bool
}

// dock draws the one prompt that waits for the user over the message field: an approval first, then a question, then the prompts that
// come from outside the transcript. The rest wait behind it and the card counts them.
var dock = m.Component(func(c *m.Ctx, p dockProps) m.Node {
	asks := m.UseStore(c, p.app.Asks)
	var approvals []*agentv1.Approval
	var questions *agentv1.Questions
	if p.shown.T != nil {
		approvals = p.shown.T.Approvals()
		questions = p.shown.T.Questions()
	}
	var here []core.Ask
	for _, ask := range asks {
		if ask.Session == "" || ask.Session == p.shown.ID {
			here = append(here, ask)
		}
	}
	waiting := len(approvals) + len(here)
	if questions.GetId() != "" {
		waiting++
	}
	switch {
	case len(approvals) > 0:
		return approvalCard(approvalProps{app: p.app, approval: approvals[0], waiting: waiting, steal: !p.covered}).Key("approval:" + approvals[0].GetId())
	case questions.GetId() != "":
		return questionCard(questionProps{app: p.app, batch: questions, waiting: waiting, steal: !p.covered}).Key("questions:" + questions.GetId())
	case len(here) > 0:
		return askCard(askProps{app: p.app, ask: here[0], waiting: waiting, steal: !p.covered}).Key("ask:" + here[0].ID)
	}
	return nil
})

// promptCard draws a prompt on the raised surface that sets it apart from the transcript.
func promptCard(th m.Theme, w *lang.Language, role m.ColorRole, title string, waiting int, rows ...m.Node) m.Node {
	head := []m.Node{m.Text(title, kit.Line().Bold().FGColor(th.RoleColor(role)).Flex(1).MinW(0))}
	if waiting > 1 {
		head = append(head, m.Text(w.N(waiting-1, "+%d more waiting", "+%d more waiting", waiting-1), kit.Line().FGColor(th.FGSecondary)))
	}
	body := append([]m.Node{m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)}, head...)}, rows...)
	return m.Surface(m.SurfaceProps{Elevation: 3, Rounded: m.RadiusLG, Shadow: true, Role: role, Tinted: true,
		Style: m.NewStyle().WPct(100).PadXY(2, 0).Col().GapAll(1).MarginTRBL(1, 0, 0, 0)}, body...)
}

// approvalProps are the data for drawing an approval prompt.
type approvalProps struct {
	app      *core.App
	approval *agentv1.Approval
	waiting  int
	// steal moves the keys to the prompt as it appears
	steal bool
}

// approvalKeys are the keys that answer an approval, by the value of the choice.
var approvalKeys = map[string]string{"once": "y", "session": "s", "always": "a", "deny": "n"}

// approvalCard draws an approval prompt: what the agent wants to do and why it needs approval, the change it makes to files, and one
// button per choice the server offers.
var approvalCard = m.Component(func(c *m.Ctx, p approvalProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	handle := m.UseApp(c)
	approval := p.approval
	reason, setReason := m.UseState(c, "")
	denying, setDenying := m.UseState(c, false)

	answer := func(value string) {
		switch value {
		case "deny":
			p.app.Deny(approval.GetId(), strings.TrimSpace(reason), false)
		case "session":
			p.app.Approve(approval.GetId(), agentv1.ApprovalScope_APPROVAL_SCOPE_SESSION, false)
		case "always":
			p.app.Approve(approval.GetId(), agentv1.ApprovalScope_APPROVAL_SCOPE_ALWAYS, false)
		default:
			p.app.Approve(approval.GetId(), agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE, false)
		}
		handle.SetFocus(focusComposer)
	}
	choices := approval.GetChoices()
	first := "once"
	if approval.GetSmartDenied() || len(choices) == 0 {
		first = "deny"
	} else if len(choices) > 0 {
		first = choices[0].GetValue()
	}
	prefix := "approval-" + approval.GetId() + "-"
	// The prompt takes the keys as it appears, and again each time the conversation comes back from under a view or a dialog.
	m.UseEffect(c, func() m.Cleanup {
		if p.steal {
			handle.SetFocus(prefix + first)
		}
		return nil
	}, p.steal)

	keys := func(ev *m.KeyEvent) {
		if denying || ev.Mod&(m.ModCtrl|m.ModAlt|m.ModSuper) != 0 {
			return
		}
		for _, choice := range choices {
			if key := approvalKeys[choice.GetValue()]; key != "" && ev.Matches(key) {
				ev.StopPropagation()
				ev.PreventDefault()
				answer(choice.GetValue())
				return
			}
		}
		if ev.Matches("r") {
			ev.StopPropagation()
			ev.PreventDefault()
			setDenying(true)
		}
	}

	title := approval.GetTitle()
	if title == "" {
		title = w.T("Allow this?")
	}
	rows := make([]m.Node, 0, 6)
	if command := strings.TrimSpace(approval.GetCommand()); command != "" {
		rows = append(rows, m.Surface(m.SurfaceProps{Elevation: -2, Borderless: true, Rounded: m.RadiusSM, Style: m.NewStyle().WPct(100).PadXY(1, 0)},
			m.Text(clip(command, 12), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapChar))))
	}
	for _, edit := range approval.GetEdits() {
		rows = append(rows, m.DiffView(m.DiffViewProps{Old: edit.GetBefore(), New: edit.GetAfter(), FileName: filepath.Base(edit.GetPath()),
			WordDiff: true, Style: m.NewStyle().WPct(100).MaxH(16)}))
	}
	if why := strings.TrimSpace(approval.GetReason()); why != "" {
		ink := th.FGSecondary
		if approval.GetSmartDenied() {
			ink = th.Error
		}
		rows = append(rows, m.Text(kit.Clean(why), m.NewStyle().FGColor(ink).WrapMode(m.WrapWord)))
	}
	if denying {
		rows = append(rows, m.Input(m.InputProps{
			ID: prefix + "reason", AutoFocus: true, Value: &reason, Placeholder: w.T("Tell the agent what to do instead"),
			OnChange: setReason, OnSubmit: func(string) { answer("deny") },
			OnKeyDown: func(ev *m.KeyEvent) {
				if ev.Key == m.KeyEscape {
					ev.StopPropagation()
					ev.PreventDefault()
					setDenying(false)
					handle.SetFocus(prefix + first)
				}
			},
			Style: m.NewStyle().WPct(100),
		}))
	}
	buttons := make([]m.Node, 0, len(choices)+1)
	for _, choice := range choices {
		value := choice.GetValue()
		variant, role := m.ButtonFlat, m.RoleDefault
		switch {
		case value == "deny":
			role = m.RoleDanger
		case value == first:
			variant, role = m.ButtonSolid, m.RolePrimary
		}
		text := choice.GetLabel()
		if key := approvalKeys[value]; key != "" {
			text += "  " + key
		}
		buttons = append(buttons, m.Button(m.ButtonProps{ID: prefix + value, Label: text, Variant: variant, Role: role, Compact: true,
			OnClick: func() { answer(value) }}))
	}
	if !denying {
		buttons = append(buttons, m.Spacer(),
			m.Button(m.ButtonProps{ID: prefix + "why", Label: w.T("Deny with a reason") + "  r", Variant: m.ButtonText, OnClick: func() { setDenying(true) }}))
	}
	rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).WrapItems().Align(m.AlignCenter)}, buttons...))
	return m.Box(m.Props{Style: m.NewStyle().WPct(100), OnKeyDown: keys},
		promptCard(th, w, m.RoleWarning, title, p.waiting, rows...))
})

// clip returns the first rows lines of text, with a count of the lines it left out.
func clip(text string, rows int) string {
	lines := strings.Split(kit.Clean(text), "\n")
	if len(lines) <= rows {
		return strings.Join(lines, "\n")
	}
	return strings.Join(lines[:rows], "\n") + fmt.Sprintf("\n+%d", len(lines)-rows)
}

// questionProps are the data for drawing a question batch.
type questionProps struct {
	app     *core.App
	batch   *agentv1.Questions
	waiting int
	steal   bool
}

// questionCard draws the first unanswered question in a batch: its choices as a list to pick from, a field for the user's own answer, and a
// masked field for a secret.
var questionCard = m.Component(func(c *m.Ctx, p questionProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	handle := m.UseApp(c)
	batch := p.batch
	typed, setTyped := m.UseState(c, "")
	marked, setMarked := m.UseState(c, map[string]bool{})
	at, setAt := m.UseState(c, 0)

	var question *agentv1.Question
	number, total := 0, len(batch.GetQuestions())
	for n, asked := range batch.GetQuestions() {
		if _, done := batch.GetAnswers()[asked.GetId()]; !done {
			question, number = asked, n+1
			break
		}
	}
	prefix := "question-" + batch.GetId() + "-" + question.GetId() + "-"
	choices := question.GetChoices()
	m.UseEffect(c, func() m.Cleanup {
		setTyped("")
		setMarked(map[string]bool{})
		setAt(0)
		return nil
	}, question.GetId())
	// The question takes the keys as it appears, and again each time the conversation comes back from under a view or a dialog.
	m.UseEffect(c, func() m.Cleanup {
		if p.steal && question != nil {
			if len(choices) > 0 {
				handle.SetFocus(prefix + "list")
			} else {
				handle.SetFocus(prefix + "own")
			}
		}
		return nil
	}, question.GetId(), p.steal)
	if question == nil {
		return nil
	}

	answer := func(values ...string) {
		p.app.Answer(batch.GetId(), question.GetId(), values)
	}
	submit := func() {
		var values []string
		for _, choice := range choices {
			if marked[choice] {
				values = append(values, choice)
			}
		}
		if own := strings.TrimSpace(typed); own != "" {
			values = append(values, own)
		}
		if len(values) > 0 {
			answer(values...)
		}
	}
	pick := func(n int) {
		if n < 0 || n >= len(choices) {
			return
		}
		if question.GetMultiSelect() {
			next := map[string]bool{}
			for k, v := range marked {
				next[k] = v
			}
			next[choices[n]] = !marked[choices[n]]
			setMarked(next)
			return
		}
		answer(choices[n])
	}
	keys := func(ev *m.KeyEvent) {
		took := true
		switch {
		case ev.Key == m.KeyUp || ev.Matches("k"):
			setAt(max(0, at-1))
		case ev.Key == m.KeyDown || ev.Matches("j"):
			setAt(min(len(choices)-1, at+1))
		case ev.Key == m.KeySpace:
			pick(at)
		case ev.Key == m.KeyEnter:
			if question.GetMultiSelect() {
				submit()
			} else {
				pick(at)
			}
		case ev.Key == m.KeyRune && ev.Rune >= '1' && ev.Rune <= '9' && int(ev.Rune-'1') < len(choices):
			setAt(int(ev.Rune - '1'))
			pick(int(ev.Rune - '1'))
		default:
			took = false
		}
		if took {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}

	title := w.T("Question")
	if from := batch.GetFrom(); from != "" {
		title = w.T("%s asks", from)
	}
	if total > 1 {
		title = fmt.Sprintf("%s  %d/%d", title, number, total)
	}
	rows := []m.Node{m.Markdown(m.MarkdownProps{Content: question.GetText(), Style: m.NewStyle().WPct(100)})}
	if len(choices) > 0 {
		list := make([]m.Node, 0, len(choices))
		for n, choice := range choices {
			mark := fmt.Sprintf("%d", n+1)
			if question.GetMultiSelect() {
				mark = "○"
				if marked[choice] {
					mark = "●"
				}
			}
			style := m.NewStyle().WPct(100).PadXY(1, 0).GapAll(2).CursorShape(m.MouseShapePointer)
			ink := th.FG
			if n == at {
				style = style.BGColor(th.FGHighlightBG)
				ink = th.FGHighlight
			}
			list = append(list, m.Row(m.Props{Key: choice, Style: style, OnClick: func(*m.MouseEvent) { setAt(n); pick(n) }},
				m.Text(mark, m.NewStyle().FGColor(th.Primary).W(1).Fixed()),
				m.Text(kit.Clean(choice), m.NewStyle().FGColor(ink).WrapMode(m.WrapWord).Flex(1).MinW(0)),
			))
		}
		rows = append(rows, m.Col(m.Props{ID: prefix + "list", Focusable: true, Style: m.NewStyle().WPct(100), OnKeyDown: keys}, list...))
	}
	if !question.GetClosed() || len(choices) == 0 {
		hint := w.T("Type your answer")
		if len(choices) > 0 {
			hint = w.T("Or type your own answer")
		}
		rows = append(rows, m.Input(m.InputProps{ID: prefix + "own", Value: &typed, Placeholder: hint, Password: question.GetSecret(),
			OnChange: setTyped, OnSubmit: func(string) { submit() }, Style: m.NewStyle().WPct(100)}))
	}
	buttons := []m.Node{}
	if question.GetMultiSelect() {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: prefix + "send", Label: w.T("Answer"), Variant: m.ButtonSolid, Compact: true, OnClick: submit}))
	}
	buttons = append(buttons, m.Spacer(), m.Button(m.ButtonProps{ID: prefix + "skip", Label: w.T("Skip questions"), Variant: m.ButtonText,
		OnClick: func() { p.app.Dismiss(batch.GetId()); handle.SetFocus(focusComposer) }}))
	rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)}, buttons...))
	return promptCard(th, w, m.RolePrimary, title, p.waiting, rows...)
})

// askProps are the data for drawing a prompt from outside the transcript.
type askProps struct {
	app     *core.App
	ask     core.Ask
	waiting int
	steal   bool
}

// askCard draws a prompt from outside the transcript: a sudo password, a one-time code, a skill's secret, the servers to connect, or
// an action on this computer.
var askCard = m.Component(func(c *m.Ctx, p askProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	handle := m.UseApp(c)
	typed, setTyped := m.UseState(c, "")
	problem, setProblem := m.UseState(c, "")
	mountCtx := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(p.app.Context())
		mountCtx.Current = ctx
		return cancel
	}, m.OnMount)
	ask := p.ask
	field := "ask-" + ask.ID
	m.UseEffect(c, func() m.Cleanup {
		if p.steal && ask.Kind != core.AskConnect {
			handle.SetFocus(field)
		}
		return nil
	}, p.steal, ask.Kind)
	settle := func(run func(ctx context.Context) error) {
		ctx := mountCtx.Current
		if ctx == nil {
			ctx = p.app.Context()
		}
		go func() {
			err := run(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setProblem(p.app.Say(err))
				return
			}
			handle.SetFocus(focusComposer)
		}()
	}
	input := func(hint string, secret bool, send func(value string)) m.Node {
		return m.Input(m.InputProps{ID: field, Value: &typed, Placeholder: hint, Password: secret, Error: problem,
			OnChange: func(next string) { setTyped(next); setProblem("") }, OnSubmit: send, Style: m.NewStyle().WPct(100)})
	}
	quiet := m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)
	skip := func(label string, run func()) m.Node {
		return m.Row(m.Props{Style: m.NewStyle().WPct(100)}, m.Spacer(),
			m.Button(m.ButtonProps{ID: field + "-skip", Label: label, Variant: m.ButtonText, OnClick: run}))
	}
	switch ask.Kind {
	case core.AskSudo:
		rows := []m.Node{code(th, ask.Sudo.GetCommand())}
		if ask.Sudo.GetAgain() {
			rows = append(rows, m.Text(w.T("Password was rejected. Try again."), m.NewStyle().FGColor(th.Error)))
		}
		send := func(value string) {
			settle(func(ctx context.Context) error { return p.app.AnswerSudo(ctx, ask.ID, value) })
		}
		rows = append(rows, input(w.T("Password for sudo"), true, send), skip(w.T("Run without sudo"), func() { send("") }))
		return promptCard(th, w, m.RoleWarning, w.T("Sudo password required"), p.waiting, rows...)
	case core.AskCode:
		where := ask.Code.GetSite()
		rows := []m.Node{}
		if hint := ask.Code.GetHint(); hint != "" {
			rows = append(rows, m.Text(kit.Clean(hint), quiet))
		}
		rows = append(rows, input(w.T("One-time code"), false, func(value string) {
			trimmed := strings.TrimSpace(value)
			if trimmed == "" {
				setProblem(w.T("Enter the one-time code, or cancel."))
				return
			}
			settle(func(ctx context.Context) error {
				accepted, err := p.app.AnswerCode(ctx, ask.ID, trimmed)
				if err == nil && !accepted {
					return lang.Errorf("This site is no longer waiting for a code.")
				}
				return err
			})
		}), skip(w.T("Cancel"), func() {
			p.app.DismissCode(ask.ID)
			handle.SetFocus(focusComposer)
		}))
		return promptCard(th, w, m.RolePrimary, w.T("One-time code requested by %s", where), p.waiting, rows...)
	case core.AskSecret:
		secret := ask.Secret
		rows := []m.Node{m.Text(kit.Clean(said(secret.GetPrompt(), secret.GetVariable())), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord))}
		if help := secret.GetHelp(); help != "" {
			rows = append(rows, m.Text(kit.Clean(help), quiet))
		}
		send := func(value string) {
			settle(func(ctx context.Context) error { return p.app.AnswerSecret(ctx, ask.ID, value) })
		}
		rows = append(rows, input(secret.GetVariable(), true, send), skip(w.T("Skip"), func() { send("") }))
		return promptCard(th, w, m.RolePrimary, w.T("Secret required for %s", secret.GetSkill()), p.waiting, rows...)
	case core.AskDevice:
		device := ask.Device
		rows := []m.Node{m.Text(kit.Clean(device.Summary), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord))}
		if device.Detail != "" {
			rows = append(rows, code(th, device.Detail))
		}
		if device.Hidden {
			rows = append(rows, m.Text(w.T("This request contains hidden characters, shown as escape sequences."), m.NewStyle().FGColor(th.Warning)))
		}
		decide := func(decision icebath.DeviceDecision) func() {
			return func() { p.app.AnswerDevice(ask.ID, decision); handle.SetFocus(focusComposer) }
		}
		rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			m.Button(m.ButtonProps{ID: field, Label: w.T("Allow once"), Variant: m.ButtonSolid, Compact: true, OnClick: decide(icebath.DeviceAllowOnce)}),
			m.Button(m.ButtonProps{ID: field + "-session", Label: w.T("Allow for this session"), Variant: m.ButtonFlat, Compact: true,
				OnClick: decide(icebath.DeviceAllowSession)}),
			m.Button(m.ButtonProps{ID: field + "-deny", Label: w.T("Deny"), Variant: m.ButtonFlat, Role: m.RoleDanger, Compact: true,
				OnClick: decide(icebath.DeviceDeny)}),
		))
		return promptCard(th, w, m.RoleWarning, w.T("Remote agent requests local access"), p.waiting, rows...)
	case core.AskConnect:
		return connectCard(connectProps{app: p.app, op: ask.Connect, waiting: p.waiting, field: field, steal: p.steal})
	}
	return nil
})

// code draws a command on the carved surface used to show commands.
func code(th m.Theme, command string) m.Node {
	return m.Surface(m.SurfaceProps{Elevation: -2, Borderless: true, Rounded: m.RadiusSM, Style: m.NewStyle().WPct(100).PadXY(1, 0)},
		m.Text(clip(command, 12), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapChar)))
}

// connectProps are the data for drawing a connection prompt.
type connectProps struct {
	app     *core.App
	op      *mcpv1.Operation
	waiting int
	field   string
	steal   bool
}

// connectCard draws a connection prompt showing requested servers, plugins, or skills, required inputs, and action buttons.
var connectCard = m.Component(func(c *m.Ctx, p connectProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	handle := m.UseApp(c)
	values, setValues := m.UseState(c, map[string]string{})
	problem, setProblem := m.UseState(c, "")
	mountCtx := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(p.app.Context())
		mountCtx.Current = ctx
		return cancel
	}, m.OnMount)
	op := p.op
	run := func(fn func(ctx context.Context) error) {
		ctx := mountCtx.Current
		if ctx == nil {
			ctx = p.app.Context()
		}
		go func() {
			err := fn(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setProblem(p.app.Say(err))
			}
		}()
	}
	set := func(key, value string) {
		next := make(map[string]string, len(values)+1)
		for k, v := range values {
			next[k] = v
		}
		next[key] = value
		setValues(next)
		setProblem("")
	}
	rows := make([]m.Node, 0, len(op.GetTargets())*2+2)
	var open []*mcpv1.TargetAnswer
	firstInput := ""
	for ti, target := range op.GetTargets() {
		name := target.GetName()
		ink := th.FGSecondary
		switch target.GetState() {
		case "connected":
			ink = th.Success
		case "failed", "not_connected":
			ink = th.Error
		case "pending", "initiated":
			ink = th.Warning
		}
		rows = append(rows, m.Row(m.Props{Key: "target:" + strconv.Itoa(ti) + ":" + name, Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1)},
			m.Text("●", m.NewStyle().FGColor(ink).W(1).Fixed()),
			m.Text(name, kit.Line().FGColor(th.FG).Bold()),
			m.Text(kit.OneLine(said(target.GetDetail(), target.GetDiscoveryError(), target.GetState())), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
		))
		if instructions := strings.TrimSpace(target.GetInstructions()); instructions != "" && !target.GetResolved() {
			rows = append(rows, m.Text(kit.Clean(instructions), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord).PadTRBL(0, 0, 0, 2)))
		}
		if link := target.GetConnectUrl(); link != "" && !target.GetResolved() {
			rows = append(rows, m.Row(m.Props{Key: "link:" + strconv.Itoa(ti), Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, 2).GapAll(1)},
				m.Button(m.ButtonProps{ID: p.field + "-open-" + strconv.Itoa(ti), Label: w.T("Open sign-in link"), Variant: m.ButtonFlat, Compact: true,
					OnClick: func() { nav.Link(link) }})))
		}
		if target.GetResolved() {
			continue
		}
		env := map[string]string{}
		for ni, need := range target.GetRequired() {
			valKey := name + ":" + need.GetName()
			inputID := p.field + "-" + strconv.Itoa(ti) + "-" + strconv.Itoa(ni)
			if firstInput == "" {
				firstInput = inputID
			}
			value, typed := values[valKey]
			if !typed {
				value = need.GetDefault()
			}
			env[need.GetName()] = value
			rows = append(rows, m.Box(m.Props{Key: inputID, Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, 2)},
				m.Input(m.InputProps{ID: inputID, Value: &value, Placeholder: said(need.GetPrompt(), need.GetName()), Password: need.GetSecret(),
					OnChange: func(next string) { set(valKey, next) }, Style: m.NewStyle().WPct(100)})))
		}
		open = append(open, &mcpv1.TargetAnswer{Name: name, Status: "approved", Env: env})
	}
	focusTarget := p.field + "-go"
	if firstInput != "" {
		focusTarget = firstInput
	} else if len(open) > 0 {
		focusTarget = p.field
	}
	m.UseEffect(c, func() m.Cleanup {
		if p.steal {
			handle.SetFocus(focusTarget)
		}
		return nil
	}, p.steal, focusTarget)
	if problem != "" {
		rows = append(rows, m.Text(kit.Clean(problem), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	skipped := make([]*mcpv1.TargetAnswer, 0, len(open))
	for _, answer := range open {
		skipped = append(skipped, &mcpv1.TargetAnswer{Name: answer.GetName(), Status: "skipped"})
	}
	rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
		m.Button(m.ButtonProps{ID: p.field, Label: w.T("Connect"), Variant: m.ButtonSolid, Compact: true, Disabled: len(open) == 0,
			OnClick: func() { run(func(ctx context.Context) error { return p.app.Respond(ctx, op, open, false, "") }) }}),
		m.Button(m.ButtonProps{ID: p.field + "-skip", Label: w.T("Skip"), Variant: m.ButtonFlat, Compact: true, Disabled: len(open) == 0,
			OnClick: func() { run(func(ctx context.Context) error { return p.app.Respond(ctx, op, skipped, false, "") }) }}),
		m.Spacer(),
		m.Button(m.ButtonProps{ID: p.field + "-go", Label: w.T("Continue with current connections"), Variant: m.ButtonText,
			OnClick: func() {
				run(func(ctx context.Context) error { return p.app.Respond(ctx, op, nil, true, "") })
				handle.SetFocus(focusComposer)
			}}),
	))
	title := w.T("Connect requested integrations")
	if action := op.GetAction(); action != "" {
		title = w.T("Agent requests to %s", action)
	}
	return promptCard(th, w, m.RolePrimary, title, p.waiting, rows...)
})
